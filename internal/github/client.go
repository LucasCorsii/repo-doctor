// Package github busca na REST API do GitHub a evidência de que o audit precisa.
// É o único pacote que faz rede; a lógica de nota fica toda em internal/audit.
package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// DefaultBaseURL é a API pública do GitHub.
const DefaultBaseURL = "https://api.github.com"

// UserAgent identifica a ferramenta (a API exige um User-Agent em toda requisição).
const UserAgent = "repo-doctor/0.1.0"

// MaxWorkflows é o teto de arquivos de workflow lidos por execução — cada um custa 1 request.
const MaxWorkflows = 5

// commitsPerPage: pedimos só a página que decide ">= 10 commits".
const commitsPerPage = 10

// maxBody limita a leitura de uma resposta (a árvore recursiva chega a 7 MB).
const maxBody = 8 << 20

var (
	ErrNotFound    = errors.New("repositório não encontrado no GitHub (confira owner/repo)")
	ErrRateLimited = errors.New("limite de requisições do GitHub atingido — defina GITHUB_TOKEN (5.000 req/h) e tente de novo")
	ErrBadToken    = errors.New("o GitHub recusou o token GITHUB_TOKEN (inválido, expirado ou sem permissão)")
	ErrNetwork     = errors.New("não foi possível conectar à API do GitHub")
)

// ErrHTTP é um status que não mapeamos para um erro específico.
type ErrHTTP struct{ Status int }

func (e ErrHTTP) Error() string { return fmt.Sprintf("o GitHub respondeu com status %d", e.Status) }

// Config configura o Client. Campos vazios recebem o padrão.
type Config struct {
	BaseURL string       // padrão https://api.github.com
	Token   string       // GITHUB_TOKEN, opcional
	Client  *http.Client // padrão: http.Client com timeout de 15s
}

// Client é o cliente da REST API. Seguro para uso concorrente.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// New cria um cliente.
func New(cfg Config) *Client {
	c := &Client{
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		token:   strings.TrimSpace(cfg.Token),
		http:    cfg.Client,
	}
	if c.baseURL == "" {
		c.baseURL = DefaultBaseURL
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: 15 * time.Second}
	}
	return c
}

// Collect reúne a evidência de um repositório. O único erro fatal é não conseguir ler o
// próprio repositório (dele vêm descrição, topics, push, homepage e licença). As falhas
// nos recursos opcionais vão nos campos *Err de Evidence para o audit marcar o que não
// foi auditado — e uma falha que se repete (rate limit, token inválido, rede) interrompe
// as buscas seguintes em vez de gastar tempo repetindo o mesmo erro.
func (c *Client) Collect(ctx context.Context, owner, repo string) (audit.Evidence, error) {
	ev := audit.Evidence{Now: time.Now()}
	if err := c.get(ctx, &ev.Repo, nil, "repos", owner, repo); err != nil {
		return audit.Evidence{}, err
	}
	// 200 com corpo null/{} decodifica sem erro em um Repo zero — isso é "não li o repositório",
	// não um repositório vazio: sem nome não há auditoria honesta possível.
	if ev.Repo.FullName == "" {
		return audit.Evidence{}, fmt.Errorf("resposta da API fora do esperado: /repos/%s/%s sem full_name", owner, repo)
	}

	giveUp := func(err error) {
		if ev.Readme == nil && ev.ReadmeErr == nil {
			ev.ReadmeErr = err
		}
		if ev.Commits == nil && ev.CommitsErr == nil {
			ev.CommitsErr = err
		}
		ev.WorkflowErr = err
	}

	if ev.Repo.DefaultBranch != "" {
		var t audit.Tree
		err := c.get(ctx, &t, url.Values{"recursive": {"1"}},
			"repos", owner, repo, "git", "trees", ev.Repo.DefaultBranch)
		switch {
		case errors.Is(err, ErrNotFound): // repositório vazio: não há árvore, e isso é um achado
		case err != nil:
			ev.TreeErr = err
			if hopeless(err) {
				giveUp(err)
				return ev, nil
			}
		default:
			ev.Tree = &t
		}
	}

	var readme fileContent
	err := c.get(ctx, &readme, nil, "repos", owner, repo, "readme")
	switch {
	case errors.Is(err, ErrNotFound): // sem README é um achado, não um erro
	case err != nil:
		ev.ReadmeErr = err
		if hopeless(err) {
			ev.CommitsErr, ev.WorkflowErr = err, err
			return ev, nil
		}
	default:
		content, derr := decodeContent(readme.Encoding, readme.Content)
		if derr != nil {
			ev.ReadmeErr = derr
		} else {
			ev.Readme = &audit.Readme{Path: readme.Path, Content: content}
		}
	}

	var commits []audit.Commit
	err = c.get(ctx, &commits, url.Values{"per_page": {strconv.Itoa(commitsPerPage)}},
		"repos", owner, repo, "commits")
	switch {
	case errors.Is(err, ErrNotFound), isStatus(err, http.StatusConflict): // histórico vazio (409)
	case err != nil:
		ev.CommitsErr = err
		if hopeless(err) {
			ev.WorkflowErr = err
			return ev, nil
		}
	default:
		ev.Commits = commits
	}

	paths := audit.WorkflowPaths(ev.Tree)
	if len(paths) > MaxWorkflows {
		ev.WorkflowErr = fmt.Errorf("%d workflow(s) além do teto de %d por execução não foram lidos", len(paths)-MaxWorkflows, MaxWorkflows)
		paths = paths[:MaxWorkflows]
	}
	for _, p := range paths {
		var wf fileContent
		err := c.get(ctx, &wf, nil, append([]string{"repos", owner, repo, "contents"}, strings.Split(p, "/")...)...)
		switch {
		case err != nil:
			// Acumula: o aviso do teto (WorkflowErr já preenchido) não pode ser sobrescrito
			// por uma falha pontual, e duas falhas não podem se sobrescrever.
			ev.WorkflowErr = errors.Join(ev.WorkflowErr, fmt.Errorf("%s: %w", p, err))
			if hopeless(err) {
				return ev, nil
			}
		default:
			content, derr := decodeContent(wf.Encoding, wf.Content)
			if derr != nil {
				ev.WorkflowErr = errors.Join(ev.WorkflowErr, fmt.Errorf("%s: %w", p, derr))
				continue
			}
			ev.Workflows = append(ev.Workflows, audit.Workflow{Path: p, Content: content})
		}
	}
	return ev, nil
}

// fileContent é a resposta da API de contents (o base64 vem com quebras de linha).
type fileContent struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

// hopeless diz se o erro vai se repetir em toda chamada seguinte.
func hopeless(err error) bool {
	return errors.Is(err, ErrRateLimited) || errors.Is(err, ErrBadToken) || errors.Is(err, ErrNetwork)
}

func isStatus(err error, status int) bool {
	var e ErrHTTP
	return errors.As(err, &e) && e.Status == status
}

// get faz um GET na API e decodifica o JSON em dst. segments são escapados um a um.
func (c *Client) get(ctx context.Context, dst any, query url.Values, segments ...string) error {
	escaped := make([]string, len(segments))
	for i, s := range segments {
		escaped[i] = url.PathEscape(s)
	}
	u := c.baseURL + "/" + strings.Join(escaped, "/")
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", UserAgent)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrNetwork
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrBadToken
	case isRateLimited(resp):
		return ErrRateLimited
	case resp.StatusCode == http.StatusForbidden && c.token != "":
		return ErrBadToken
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode >= 300:
		return ErrHTTP{Status: resp.StatusCode}
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(dst); err != nil {
		return fmt.Errorf("resposta da API fora do esperado em %s: %w", u, err)
	}
	return nil
}

// isRateLimited: 429, ou 403 com cota esgotada / Retry-After (limite secundário).
func isRateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	return resp.StatusCode == http.StatusForbidden &&
		(resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")
}

// decodeContent decodifica o campo `content` da API de contents. O base64 do GitHub vem
// com quebras de linha a cada 60 caracteres, que o decoder padrão rejeita.
func decodeContent(encoding, content string) (string, error) {
	switch encoding {
	case "", "utf-8":
		return content, nil
	case "base64":
		b, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(content))
		if err != nil {
			return "", fmt.Errorf("conteúdo base64 inválido: %w", err)
		}
		return string(b), nil
	case "none":
		// Documentado pela REST para arquivos acima de 1 MB: o conteúdo não vem. Isso é
		// "não lido" (critério não auditado), nunca "arquivo vazio".
		return "", errors.New("arquivo acima do limite de 1 MB da API de contents — conteúdo não lido")
	}
	return "", fmt.Errorf("codificação de conteúdo desconhecida: %q", encoding)
}
