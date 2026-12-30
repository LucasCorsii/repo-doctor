package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// b64 codifica como a API devolve: base64 com quebra de linha a cada 60 colunas.
func b64(s string) string {
	raw := base64.StdEncoding.EncodeToString([]byte(s))
	var b strings.Builder
	for len(raw) > 60 {
		b.WriteString(raw[:60])
		b.WriteByte('\n')
		raw = raw[60:]
	}
	b.WriteString(raw)
	return b.String()
}

const (
	exampleReadme   = "# Olá\n\nDemo: https://x.dev\n\n## Uso\n"
	exampleWorkflow = "steps:\n  - run: go test ./...\n"
)

// workflowTree é a árvore de exemplo com n workflows (wf-1.yml … wf-n.yml) e os arquivos base.
func workflowTree(n int) audit.Tree {
	tree := audit.Tree{}
	for i := 1; i <= n; i++ {
		tree.Entries = append(tree.Entries, audit.TreeEntry{
			Path: fmt.Sprintf(".github/workflows/wf-%d.yml", i), Type: "blob", Size: 10,
		})
	}
	tree.Entries = append(tree.Entries,
		audit.TreeEntry{Path: "main_test.go", Type: "blob", Size: 10},
		audit.TreeEntry{Path: "README.md", Type: "blob", Size: 10},
		audit.TreeEntry{Path: "LICENSE", Type: "blob", Size: 10},
	)
	return tree
}

func exampleCommits(n int) []audit.Commit {
	c := make([]audit.Commit, n)
	for i := range c {
		c[i].Commit.Message = "Corrige o parser de flags depois do argumento"
	}
	return c
}

func defaultBodies() map[string]any {
	return map[string]any{
		"/repos/o/r": map[string]any{
			"full_name": "o/r", "description": "desc", "homepage": "", "topics": []string{"a", "b", "c"},
			"language": "Go", "pushed_at": "2026-12-29T00:00:00Z",
			"license": map[string]string{"key": "mit", "spdx_id": "MIT"}, "default_branch": "main",
		},
		"/repos/o/r/git/trees/main": workflowTree(1),
		"/repos/o/r/readme":         fileContent{Path: "README.md", Encoding: "base64", Content: b64(exampleReadme)},
		"/repos/o/r/commits":        exampleCommits(10),
		"/repos/o/r/contents/.github/workflows/wf-1.yml": fileContent{
			Path: ".github/workflows/wf-1.yml", Encoding: "base64", Content: b64(exampleWorkflow),
		},
	}
}

// reply é uma resposta forçada: status e, para 403, se leva o header de cota esgotada.
type reply struct {
	status      int
	rateLimited bool
	body        any
}

// fakeAPI imita a REST do GitHub para o repositório o/r e registra o que recebeu.
type fakeAPI struct {
	mu      sync.Mutex
	hits    []string         // "MÉTODO /caminho?query" na ordem, com o caminho escapado
	header  http.Header      // headers da última requisição
	replies map[string]reply // por caminho (sem query); o que faltar usa o padrão de exemplo
	bodies  map[string]any
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits = append(f.hits, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery)
	f.header = r.Header.Clone()
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if rp, ok := f.replies[r.URL.Path]; ok {
		if rp.rateLimited {
			w.Header().Set("X-RateLimit-Remaining", "0")
		}
		w.WriteHeader(rp.status)
		if s, isStr := rp.body.(string); isStr {
			fmt.Fprint(w, s)
		} else {
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "fake"})
		}
		return
	}
	body, ok := f.bodies[r.URL.Path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"message":"Not Found"}`)
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}

func newFake(t *testing.T, token string) (*Client, *fakeAPI) {
	t.Helper()
	f := &fakeAPI{replies: map[string]reply{}, bodies: defaultBodies()}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL, Token: token, Client: srv.Client()}), f
}

func TestCollectHappyPath(t *testing.T) {
	c, f := newFake(t, "ghp_token")
	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	want := []string{
		"GET /repos/o/r?",
		"GET /repos/o/r/git/trees/main?recursive=1",
		"GET /repos/o/r/readme?",
		"GET /repos/o/r/commits?per_page=10",
		"GET /repos/o/r/contents/.github/workflows/wf-1.yml?",
	}
	if strings.Join(f.hits, "\n") != strings.Join(want, "\n") {
		t.Errorf("requisições:\n%s\nqueria:\n%s", strings.Join(f.hits, "\n"), strings.Join(want, "\n"))
	}

	if got := f.header.Get("Authorization"); got != "Bearer ghp_token" {
		t.Errorf("Authorization = %q", got)
	}
	for h, want := range map[string]string{
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
		"User-Agent":           UserAgent,
	} {
		if got := f.header.Get(h); got != want {
			t.Errorf("%s = %q, queria %q", h, got, want)
		}
	}

	if ev.Repo.FullName != "o/r" || ev.Repo.License == nil || ev.Repo.License.SPDXID != "MIT" {
		t.Errorf("repo mal decodificado: %+v", ev.Repo)
	}
	if ev.Tree == nil || len(ev.Tree.Entries) != 4 {
		t.Errorf("árvore mal decodificada: %+v", ev.Tree)
	}
	if ev.Readme == nil || ev.Readme.Path != "README.md" || ev.Readme.Content != exampleReadme {
		t.Errorf("README mal decodificado: %+v", ev.Readme)
	}
	if len(ev.Commits) != 10 || ev.Commits[0].Subject() != "Corrige o parser de flags depois do argumento" {
		t.Errorf("commits mal decodificados: %d", len(ev.Commits))
	}
	if len(ev.Workflows) != 1 || ev.Workflows[0].Content != exampleWorkflow {
		t.Errorf("workflow mal decodificado: %+v", ev.Workflows)
	}
	if ev.TreeErr != nil || ev.ReadmeErr != nil || ev.CommitsErr != nil || ev.WorkflowErr != nil {
		t.Errorf("sem erros esperados: %v %v %v %v", ev.TreeErr, ev.ReadmeErr, ev.CommitsErr, ev.WorkflowErr)
	}
	if ev.Now.IsZero() {
		t.Error("Now deveria estar preenchido")
	}
}

func TestCollectWithoutTokenSendsNoAuthorization(t *testing.T) {
	c, f := newFake(t, "  ")
	if _, err := c.Collect(context.Background(), "o", "r"); err != nil {
		t.Fatal(err)
	}
	if got := f.header.Get("Authorization"); got != "" {
		t.Errorf("sem token não deveria mandar Authorization, veio %q", got)
	}
}

func TestCollectStopsAtRateLimit(t *testing.T) {
	c, f := newFake(t, "")
	f.replies["/repos/o/r/git/trees/main"] = reply{status: http.StatusForbidden, rateLimited: true}

	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatalf("rate limit em recurso opcional não é fatal: %v", err)
	}
	for name, err := range map[string]error{"TreeErr": ev.TreeErr, "ReadmeErr": ev.ReadmeErr, "CommitsErr": ev.CommitsErr, "WorkflowErr": ev.WorkflowErr} {
		if !errors.Is(err, ErrRateLimited) {
			t.Errorf("%s = %v, queria ErrRateLimited", name, err)
		}
	}
	if len(f.hits) != 2 {
		t.Errorf("deveria parar depois do rate limit (2 requisições), fez %d: %q", len(f.hits), f.hits)
	}
}

func TestCollectMissingOptionalResourcesAreFindings(t *testing.T) {
	c, f := newFake(t, "")
	f.bodies = map[string]any{"/repos/o/r": defaultBodies()["/repos/o/r"]} // tudo mais dá 404, como num repo recém-criado

	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatalf("repo vazio não é erro: %v", err)
	}
	if ev.Tree != nil || ev.Readme != nil || ev.Commits != nil || len(ev.Workflows) != 0 {
		t.Errorf("recurso ausente deveria ficar vazio: %+v", ev)
	}
	if ev.TreeErr != nil || ev.ReadmeErr != nil || ev.CommitsErr != nil || ev.WorkflowErr != nil {
		t.Errorf("404 em recurso opcional não é erro de coleta: %v %v %v %v", ev.TreeErr, ev.ReadmeErr, ev.CommitsErr, ev.WorkflowErr)
	}
}

func TestCollectCommits409IsEmptyHistory(t *testing.T) {
	c, f := newFake(t, "")
	f.replies["/repos/o/r/commits"] = reply{status: http.StatusConflict}
	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if ev.Commits != nil || ev.CommitsErr != nil {
		t.Errorf("409 = histórico vazio, veio %v / %v", ev.Commits, ev.CommitsErr)
	}
}

func TestCollectWorkflowCap(t *testing.T) {
	c, f := newFake(t, "")
	f.bodies["/repos/o/r/git/trees/main"] = workflowTree(7)
	for i := 1; i <= 7; i++ {
		path := fmt.Sprintf("/repos/o/r/contents/.github/workflows/wf-%d.yml", i)
		f.bodies[path] = fileContent{Encoding: "base64", Content: b64(exampleWorkflow)}
	}

	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Workflows) != MaxWorkflows {
		t.Errorf("workflows lidos = %d, queria %d", len(ev.Workflows), MaxWorkflows)
	}
	if ev.WorkflowErr == nil || !strings.Contains(ev.WorkflowErr.Error(), "teto") {
		t.Errorf("deveria avisar que o teto foi atingido, veio %v", ev.WorkflowErr)
	}
	contents := 0
	for _, h := range f.hits {
		if strings.Contains(h, "/contents/") {
			contents++
		}
	}
	if contents != MaxWorkflows {
		t.Errorf("requisições de contents = %d, queria %d", contents, MaxWorkflows)
	}
}

func TestCollectEscapesPathSegments(t *testing.T) {
	c, f := newFake(t, "")
	f.bodies["/repos/o w/r"] = defaultBodies()["/repos/o/r"] // r.URL.Path chega decodificado
	if _, err := c.Collect(context.Background(), "o w", "r"); err != nil {
		t.Fatal(err)
	}
	if len(f.hits) == 0 || !strings.HasPrefix(f.hits[0], "GET /repos/o%20w/r?") {
		t.Errorf("segmentos deveriam ser escapados, veio %q", f.hits)
	}
}

func TestCollectNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close() // porta fechada: falha de conexão real, sem rede

	c := New(Config{BaseURL: base, Client: &http.Client{Timeout: 2 * time.Second}})
	_, err := c.Collect(context.Background(), "o", "r")
	if !errors.Is(err, ErrNetwork) {
		t.Errorf("erro = %v, queria ErrNetwork", err)
	}
}

func TestCollectFatalErrors(t *testing.T) {
	tests := []struct {
		name   string
		reply  reply
		token  string
		want   error
		substr string
	}{
		{"404 no repo", reply{status: http.StatusNotFound}, "", ErrNotFound, ""},
		{"401", reply{status: http.StatusUnauthorized}, "ghp_x", ErrBadToken, ""},
		{"403 com token", reply{status: http.StatusForbidden}, "ghp_x", ErrBadToken, ""},
		{"403 com cota esgotada", reply{status: http.StatusForbidden, rateLimited: true}, "", ErrRateLimited, ""},
		{"429", reply{status: http.StatusTooManyRequests}, "", ErrRateLimited, ""},
		{"500", reply{status: http.StatusInternalServerError}, "", ErrHTTP{Status: 500}, ""},
		{"JSON inválido", reply{status: http.StatusOK, body: "<html>"}, "", nil, "fora do esperado"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, f := newFake(t, tt.token)
			f.replies["/repos/o/r"] = tt.reply

			_, err := c.Collect(context.Background(), "o", "r")
			if err == nil {
				t.Fatal("esperava erro fatal")
			}
			if tt.substr != "" {
				if !strings.Contains(err.Error(), tt.substr) {
					t.Errorf("erro = %v, deveria conter %q", err, tt.substr)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Errorf("erro = %v, queria %v", err, tt.want)
			}
		})
	}
}

func TestCollectRateLimitMidwayKeepsWhatWasRead(t *testing.T) {
	c, f := newFake(t, "")
	f.replies["/repos/o/r/commits"] = reply{status: http.StatusForbidden, rateLimited: true}

	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if ev.Tree == nil || ev.Readme == nil {
		t.Error("árvore e README foram lidos antes do rate limit e deveriam estar presentes")
	}
	if !errors.Is(ev.CommitsErr, ErrRateLimited) || !errors.Is(ev.WorkflowErr, ErrRateLimited) {
		t.Errorf("CommitsErr/WorkflowErr = %v / %v, queria ErrRateLimited", ev.CommitsErr, ev.WorkflowErr)
	}
	if len(f.hits) != 4 {
		t.Errorf("deveria parar depois do commits (4 requisições), fez %d: %q", len(f.hits), f.hits)
	}
}

func TestCollectUndecodableReadmeIsUnavailable(t *testing.T) {
	c, f := newFake(t, "")
	f.bodies["/repos/o/r/readme"] = fileContent{Encoding: "base64", Content: "!!!"}
	f.bodies["/repos/o/r/contents/.github/workflows/wf-1.yml"] = fileContent{Encoding: "hex", Content: "abc"}

	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if ev.Readme != nil || ev.ReadmeErr == nil || !strings.Contains(ev.ReadmeErr.Error(), "base64") {
		t.Errorf("README ilegível deveria virar ReadmeErr: %v / %v", ev.Readme, ev.ReadmeErr)
	}
	if len(ev.Workflows) != 0 || ev.WorkflowErr == nil || !strings.Contains(ev.WorkflowErr.Error(), "wf-1.yml") {
		t.Errorf("workflow ilegível deveria virar WorkflowErr com o caminho: %v / %v", ev.Workflows, ev.WorkflowErr)
	}
}

func TestCollectForbiddenWithoutQuotaIsGenericHTTPError(t *testing.T) {
	c, f := newFake(t, "")
	f.replies["/repos/o/r"] = reply{status: http.StatusForbidden} // sem header de cota: não é rate limit

	_, err := c.Collect(context.Background(), "o", "r")
	if !errors.Is(err, ErrHTTP{Status: http.StatusForbidden}) {
		t.Errorf("erro = %v, queria ErrHTTP 403", err)
	}
}

func TestCollectRepoWithoutDefaultBranchSkipsTree(t *testing.T) {
	c, f := newFake(t, "")
	f.bodies["/repos/o/r"] = map[string]any{"full_name": "o/r", "default_branch": ""}

	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range f.hits {
		if strings.Contains(h, "/git/trees/") {
			t.Errorf("sem branch padrão não deveria pedir a árvore: %q", f.hits)
		}
	}
	if ev.Tree != nil || ev.TreeErr != nil {
		t.Errorf("árvore deveria ficar vazia e sem erro, veio %v / %v", ev.Tree, ev.TreeErr)
	}
}

func TestCollectRejectsRepoWithoutFullName(t *testing.T) {
	// 200 com null/{} decodifica em Repo zero sem erro: isso é "não li o repositório", não um repo vazio.
	for name, body := range map[string]string{"null": "null", "objeto vazio": `{}`} {
		c, f := newFake(t, "")
		f.bodies["/repos/o/r"] = body
		_, err := c.Collect(context.Background(), "o", "r")
		if err == nil || !strings.Contains(err.Error(), "fora do esperado") {
			t.Errorf("%s: esperava erro fatal por resposta sem full_name, veio %v", name, err)
		}
		if len(f.hits) != 1 {
			t.Errorf("%s: não deveria pedir mais nada depois de um repo ilegível, fez %q", name, f.hits)
		}
	}
}

func TestCollectWorkflowErrorsAccumulate(t *testing.T) {
	// Teto atingido e um workflow em 500: os dois fatos precisam aparecer no aviso.
	c, f := newFake(t, "")
	f.bodies["/repos/o/r/git/trees/main"] = workflowTree(7)
	for i := 1; i <= 5; i++ {
		path := fmt.Sprintf("/repos/o/r/contents/.github/workflows/wf-%d.yml", i)
		f.bodies[path] = fileContent{Encoding: "base64", Content: b64(exampleWorkflow)}
	}
	f.replies["/repos/o/r/contents/.github/workflows/wf-2.yml"] = reply{status: http.StatusInternalServerError}

	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	msg := ev.WorkflowErr.Error()
	if !strings.Contains(msg, "teto") || !strings.Contains(msg, "wf-2.yml") || !strings.Contains(msg, "500") {
		t.Errorf("WorkflowErr deveria acumular teto e falha do wf-2, veio %q", msg)
	}
}

func TestDecodeContent(t *testing.T) {
	tests := []struct {
		name     string
		encoding string
		content  string
		want     string
		wantErr  bool
	}{
		{"base64 com quebras de linha", "base64", b64("olá, mundo"), "olá, mundo", false},
		{"utf-8 passa direto", "utf-8", "texto", "texto", false},
		{"sem encoding passa direto", "", "texto", "texto", false},
		{"base64 inválido", "base64", "!!!", "", true},
		{"none é arquivo acima de 1 MB: não lido, não vazio", "none", "", "", true},
		{"encoding desconhecida", "hex", "abc", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeContent(tt.encoding, tt.content)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("decodeContent = %q, %v; queria %q, err=%v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestNewAppliesDefaults(t *testing.T) {
	c := New(Config{BaseURL: "https://example.test/"})
	if c.baseURL != "https://example.test" {
		t.Errorf("baseURL = %q, queria sem barra final", c.baseURL)
	}
	if c.http.Timeout != 15*time.Second {
		t.Errorf("timeout padrão = %v", c.http.Timeout)
	}
	if d := New(Config{}); d.baseURL != DefaultBaseURL || d.http == nil {
		t.Errorf("Config{} deveria usar %s com cliente padrão, veio %+v", DefaultBaseURL, d)
	}
}
