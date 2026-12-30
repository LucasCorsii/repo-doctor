package qa

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
	"github.com/LucasCorsii/repo-doctor/internal/github"
)

// Baseline do hub: cliente real + GitHub falso + audit → 100/100 sem avisos em 5 requisições.
func TestClientBaselineIsPerfectInFiveRequests(t *testing.T) {
	c, f := newFake(t, "")
	res := audit.Run(collect(t, c))
	if res.Score != 100 || res.Color != audit.ColorGreen || len(res.Warnings) != 0 || len(res.Checks) != 14 {
		t.Errorf("baseline: %d/100 %s com %d critérios e avisos %q; queria 100 green, 14 critérios, sem avisos", res.Score, res.Color, len(res.Checks), res.Warnings)
	}
	if n := len(f.hitList()); n != 5 {
		t.Errorf("requisições = %d, queria 5: %q", n, f.hitList())
	}
}

// Promessa (README): o repositório é o único erro fatal — e "nunca inventa nota": um 200 cujo corpo
// não contém o repositório (null / {}) não pode virar sucesso com Repo zero.
func TestCollectRejectsRepoBodyWithoutRepository(t *testing.T) {
	for name, body := range map[string]string{"corpo null": "null", "objeto vazio": `{}`, "array": `[]`} {
		c, f := newFake(t, "")
		f.routes["/repos/o/r"] = ghReply{body: body}
		ev, err := c.Collect(context.Background(), "o", "r")
		if err == nil && ev.Repo.FullName == "" {
			res := audit.Run(ev)
			t.Errorf("%s: Collect devolveu sucesso com Repo zero — a auditoria reporta %q com %d/100 e %d avisos como se tivesse lido o repositório; queria erro fatal", name, res.Repo, res.Score, len(res.Warnings))
		}
	}
}

// Promessa (README): "nunca inventa nota". A API de contents devolve encoding "none" e content ""
// para arquivos acima de 1 MB (limite documentado da REST): isso é "não lido", não "README vazio".
func TestCollectReadmeTooLargeIsNotAuditedAsEmpty(t *testing.T) {
	c, f := newFake(t, "")
	f.routes["/repos/o/r/readme"] = ghReply{body: `{"type":"file","path":"README.md","encoding":"none","content":"","size":1500000}`}
	ev := collect(t, c)
	if ev.ReadmeErr == nil {
		res := audit.Run(ev)
		link, sections := checkByID(t, res.Checks, "readme_link"), checkByID(t, res.Checks, "readme_sections")
		t.Errorf("README de 1,5 MB (encoding none) virou Readme %+v sem ReadmeErr; a auditoria afirma %q (%d/5) e %q (%d/5) sobre um conteúdo que nunca viu; queria ReadmeErr (não auditado + aviso)", ev.Readme, link.Detail, link.Points, sections.Detail, sections.Points)
	}
}

// Promessa (README): idem para workflow — encoding "none" é workflow não lido, não "CI não roda testes".
func TestCollectWorkflowTooLargeIsNotAuditedAsNoTests(t *testing.T) {
	c, f := newFake(t, "")
	f.routes["/repos/o/r/contents/.github/workflows/ci.yml"] = ghReply{body: `{"type":"file","encoding":"none","content":"","size":2000000}`}
	res := audit.Run(collect(t, c))
	if ci := checkByID(t, res.Checks, "ci_tests"); ci.Audited {
		t.Errorf("workflow de 2 MB (encoding none) foi auditado como %q com dica %q — falso ganho sobre um arquivo que nunca foi lido; queria não auditado (?) + aviso", ci.Detail, ci.Hint)
	}
}

type stopCase struct {
	name     string
	setup    func(*fakeGH)
	wantHits int
	wantErr  error
}

// Promessa (README): "para de pedir" num erro que certamente se repete — em qualquer ponto da coleta.
func TestCollectStopsAtFirstHopelessError(t *testing.T) {
	cases := []stopCase{
		{"rate limit no README", func(f *fakeGH) { f.routes["/repos/o/r/readme"] = rl() }, 3, github.ErrRateLimited},
		{"rate limit no 2º de 3 workflows", func(f *fakeGH) {
			routeWorkflows(f, 3, qaWorkflow)
			f.routes["/repos/o/r/contents/.github/workflows/wf-2.yml"] = rl()
		}, 6, github.ErrRateLimited},
		{"token recusado no README", func(f *fakeGH) {
			f.routes["/repos/o/r/readme"] = ghReply{status: http.StatusUnauthorized, body: `{}`}
		}, 3, github.ErrBadToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, f := newFake(t, "")
			tc.setup(f)
			ev := collect(t, c)
			if n := len(f.hitList()); n != tc.wantHits {
				t.Errorf("requisições = %d, queria %d: %q", n, tc.wantHits, f.hitList())
			}
			if f.hitCount("wf-3") != 0 {
				t.Errorf("pediu um workflow depois do erro fatal-recurso: %q", f.hitList())
			}
			if len(ev.Workflows) != 1 && tc.wantHits == 6 {
				t.Errorf("workflows lidos = %d, queria 1 (só o de antes do rate limit)", len(ev.Workflows))
			}
			for name, err := range map[string]error{"ReadmeErr": ev.ReadmeErr, "CommitsErr": ev.CommitsErr, "WorkflowErr": ev.WorkflowErr} {
				if err != nil && !errors.Is(err, tc.wantErr) {
					t.Errorf("%s = %v, queria %v", name, err, tc.wantErr)
				}
			}
		})
	}
}

// Promessa (README): só erros que "certamente se repetem" interrompem — um 500 num recurso ou um
// 404 num workflow é isolado: o resto é lido e o que falhou vira *Err (não auditado).
func TestCollectContinuesAfterSporadicErrors(t *testing.T) {
	c, f := newFake(t, "")
	routeWorkflows(f, 2, qaWorkflow)
	f.routes["/repos/o/r/readme"] = ghReply{status: http.StatusInternalServerError, body: `{}`}
	f.routes["/repos/o/r/contents/.github/workflows/wf-1.yml"] = ghReply{status: http.StatusNotFound, body: `{"message":"Not Found"}`}
	ev := collect(t, c)

	if n := len(f.hitList()); n != 6 {
		t.Errorf("requisições = %d, queria 6 (erro pontual não interrompe): %q", n, f.hitList())
	}
	var status github.ErrHTTP
	if !errors.As(ev.ReadmeErr, &status) || status.Status != http.StatusInternalServerError {
		t.Errorf("ReadmeErr = %v, queria ErrHTTP 500", ev.ReadmeErr)
	}
	if ev.Tree == nil || len(ev.Commits) != 10 {
		t.Errorf("árvore/commits deveriam ter sido lidos depois do 500: %v / %d", ev.Tree, len(ev.Commits))
	}
	if len(ev.Workflows) != 1 || !strings.HasSuffix(ev.Workflows[0].Path, "wf-2.yml") {
		t.Errorf("deveria ter lido só o wf-2 depois do 404 no wf-1, veio %+v", ev.Workflows)
	}
	if ev.WorkflowErr == nil || !strings.Contains(ev.WorkflowErr.Error(), "wf-1.yml") {
		t.Errorf("WorkflowErr deveria citar o wf-1, veio %v", ev.WorkflowErr)
	}
	res := audit.Run(ev)
	for _, id := range []string{"readme", "deploy"} {
		if ch := checkByID(t, res.Checks, id); ch.Audited {
			t.Errorf("%s deveria estar não auditado (README com 500), veio %+v", id, ch)
		}
	}
	if joined := strings.Join(res.Warnings, "\n"); !strings.Contains(joined, "README") || !strings.Contains(joined, "wf-1.yml") {
		t.Errorf("avisos deveriam citar o README e o wf-1 separadamente: %q", res.Warnings)
	}
}

// ---- redirect: o token não pode viajar ----

type hop struct{ host, auth string }

// hopRecorder encaminha qualquer host para o mesmo httptest (sem DNS) e anota host + Authorization.
type hopRecorder struct {
	mu     sync.Mutex
	hops   []hop
	target *httptest.Server
}

func (h *hopRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	h.mu.Lock()
	h.hops = append(h.hops, hop{host: req.URL.Host, auth: req.Header.Get("Authorization")})
	h.mu.Unlock()
	clone := req.Clone(req.Context())
	clone.URL.Scheme = "http"
	clone.URL.Host = h.target.Listener.Addr().String()
	clone.Host = ""
	return http.DefaultTransport.RoundTrip(clone)
}

func (h *hopRecorder) list() []hop {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hop(nil), h.hops...)
}

// newRedirectClient manda /repos/o/r devolver 302 para location, com o BaseURL "api.github.com".
func newRedirectClient(t *testing.T, location string) (*github.Client, *hopRecorder) {
	t.Helper()
	f := &fakeGH{routes: map[string]ghReply{}}
	f.routes["/repos/o/r"] = ghReply{status: http.StatusFound, header: map[string]string{"Location": location}, body: `{}`}
	f.routes["/repositories/123"] = ghReply{body: repoJSON("")}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	rec := &hopRecorder{target: srv}
	return github.New(github.Config{BaseURL: "http://api.github.com", Token: "ghp_segredo", Client: &http.Client{Transport: rec}}), rec
}

// Promessa (SKILL): GITHUB_TOKEN opcional — e o token nunca viaja para outro host num redirect;
// no mesmo host (GitHub redireciona repo renomeado para /repositories/id) ele precisa seguir.
func TestCollectDoesNotLeakTokenOnCrossHostRedirect(t *testing.T) {
	t.Run("outro host: Authorization é removida", func(t *testing.T) {
		c, rec := newRedirectClient(t, "http://evil.example.net/steal")
		_, _ = c.Collect(context.Background(), "o", "r")
		hops := rec.list()
		if len(hops) != 2 {
			t.Fatalf("esperava 2 saltos (API → redirect), veio %+v", hops)
		}
		if hops[0].auth != "Bearer ghp_segredo" {
			t.Errorf("1º salto deveria levar o token: %+v", hops[0])
		}
		if hops[1].auth != "" {
			t.Errorf("token vazou para %q: Authorization=%q", hops[1].host, hops[1].auth)
		}
	})
	t.Run("mesmo host: o token segue", func(t *testing.T) {
		c, rec := newRedirectClient(t, "http://api.github.com/repositories/123")
		collect(t, c)
		hops := rec.list()
		if len(hops) < 2 || hops[1].auth != "Bearer ghp_segredo" {
			t.Errorf("redirect para o mesmo host deveria manter o token: %+v", hops)
		}
	})
}

// Promessa (client.go): "Seguro para uso concorrente" — 16 coletas em paralelo no mesmo Client (rodar com -race).
func TestCollectConcurrentOnSharedClient(t *testing.T) {
	c, f := newFake(t, "")
	const n = 16
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ev, err := c.Collect(context.Background(), "o", "r")
			switch {
			case err != nil:
				errs <- err
			case ev.Repo.FullName != "o/r" || ev.Tree == nil || ev.Readme == nil || len(ev.Commits) != 10 || len(ev.Workflows) != 1:
				errs <- fmt.Errorf("evidência inconsistente: %+v", ev)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got := len(f.hitList()); got != n*5 {
		t.Errorf("requisições = %d, queria %d", got, n*5)
	}
}

// Promessa (client.go): "segments são escapados um a um" — branch e workflow com /, espaço, % e unicode.
func TestCollectEscapesBranchAndWorkflowNames(t *testing.T) {
	c, f := newFake(t, "")
	const branch = "feat/v2.0 x%"
	const wf = ".github/workflows/ci 100% ünïcode.yml"
	f.routes["/repos/o/r"] = ghReply{body: repoJSON(branch)}
	f.routes["/repos/o/r/git/trees/"+branch] = ghReply{body: treeJSON("README.md", "LICENSE", "main_test.go", wf)}
	f.routes["/repos/o/r/contents/"+wf] = ghReply{body: fileJSON(wf, "base64", b64(qaWorkflow))}
	ev := collect(t, c)
	want := []string{
		"GET /repos/o/r/git/trees/feat%2Fv2.0%20x%25?recursive=1",
		"GET /repos/o/r/contents/.github/workflows/ci%20100%25%20%C3%BCn%C3%AFcode.yml?",
	}
	for _, w := range want {
		if !slices.Contains(f.hitList(), w) {
			t.Errorf("requisição %q ausente — escapamento errado; hits: %q", w, f.hitList())
		}
	}
	if len(ev.Workflows) != 1 || ev.Workflows[0].Path != wf {
		t.Errorf("workflow deveria ser lido com o caminho original, veio %+v", ev.Workflows)
	}
}

// Promessa (client.go): owner com "/" é UM segmento — não vira traversal de caminho na API.
func TestCollectEscapesOwnerWithSlash(t *testing.T) {
	c, f := newFake(t, "")
	_, _ = c.Collect(context.Background(), "o/r", "x")
	if hits := f.hitList(); len(hits) == 0 || hits[0] != "GET /repos/o%2Fr/x?" {
		t.Errorf("owner com / deveria virar um segmento só: %q", hits)
	}
}

// Promessa (README): classificação de erros — 403 com Retry-After (limite secundário) e 429 são
// rate limit mesmo com token (não "token recusado").
func TestCollectClassifiesRateLimitVariants(t *testing.T) {
	cases := []struct {
		name  string
		reply ghReply
		token string
		want  error
	}{
		{"403 + Retry-After sem token", ghReply{status: http.StatusForbidden, header: map[string]string{"Retry-After": "30"}, body: `{}`}, "", github.ErrRateLimited},
		{"403 + Retry-After com token", ghReply{status: http.StatusForbidden, header: map[string]string{"Retry-After": "30"}, body: `{}`}, "ghp_x", github.ErrRateLimited},
		{"403 + cota esgotada com token", rl(), "ghp_x", github.ErrRateLimited},
		{"429 com token", ghReply{status: http.StatusTooManyRequests, body: `{}`}, "ghp_x", github.ErrRateLimited},
		{"401 com token", ghReply{status: http.StatusUnauthorized, body: `{}`}, "ghp_x", github.ErrBadToken},
		{"403 sem cabeçalho de cota e sem token", ghReply{status: http.StatusForbidden, body: `{}`}, "", github.ErrHTTP{Status: http.StatusForbidden}},
	}
	for _, tc := range cases {
		c, f := newFake(t, tc.token)
		f.routes["/repos/o/r"] = tc.reply
		_, err := c.Collect(context.Background(), "o", "r")
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: erro = %v, queria %v", tc.name, err, tc.want)
		}
	}
}

// Promessa (README): corpo malformado num recurso OPCIONAL vira *Err (não auditado) — nunca dado inventado.
func TestCollectMalformedOptionalBodiesAreHonest(t *testing.T) {
	commitsErr := func(e audit.Evidence) error { return e.CommitsErr }
	treeErr := func(e audit.Evidence) error { return e.TreeErr }
	readmeErr := func(e audit.Evidence) error { return e.ReadmeErr }
	workflowErr := func(e audit.Evidence) error { return e.WorkflowErr }
	cases := []struct {
		name, path, body string
		pick             func(audit.Evidence) error
	}{
		{"commits como objeto", "/repos/o/r/commits", `{}`, commitsErr},
		{"mensagem de commit numérica", "/repos/o/r/commits", `[{"commit":{"message":123}}]`, commitsErr},
		{"árvore com truncated como string", "/repos/o/r/git/trees/main", `{"truncated":"yes","tree":[]}`, treeErr},
		{"árvore com tree não-array", "/repos/o/r/git/trees/main", `{"truncated":true,"tree":"x"}`, treeErr},
		{"README base64 inválido", "/repos/o/r/readme", `{"encoding":"base64","content":"@@@"}`, readmeErr},
		{"workflow com encoding hex", "/repos/o/r/contents/.github/workflows/ci.yml", `{"encoding":"hex","content":"ab"}`, workflowErr},
	}
	for _, tc := range cases {
		c, f := newFake(t, "")
		f.routes[tc.path] = ghReply{body: tc.body}
		ev := collect(t, c)
		if err := tc.pick(ev); err == nil {
			t.Errorf("%s: corpo malformado em %s foi aceito sem *Err — dado inventado", tc.name, tc.path)
			continue
		}
		res := audit.Run(ev)
		unaudited := 0
		for _, ch := range res.Checks {
			if !ch.Audited {
				unaudited++
			}
		}
		if unaudited == 0 || len(res.Warnings) == 0 {
			t.Errorf("%s: %d não auditados, %d avisos — queria o critério dependente não auditado e um aviso", tc.name, unaudited, len(res.Warnings))
		}
	}
}

// Promessa (README): repositório recém-criado — 404/409 nos recursos opcionais são achados, não erros.
func TestCollectEmptyRepoIsFindingsNotErrors(t *testing.T) {
	c, f := newFake(t, "")
	f.routes["/repos/o/r"] = ghReply{body: repoJSON("main")}
	notFound := ghReply{status: http.StatusNotFound, body: `{"message":"Not Found"}`}
	f.routes["/repos/o/r/git/trees/main"] = notFound
	f.routes["/repos/o/r/readme"] = notFound
	f.routes["/repos/o/r/commits"] = ghReply{status: http.StatusConflict, body: `{"message":"Git Repository is empty."}`}
	ev := collect(t, c)
	if ev.TreeErr != nil || ev.ReadmeErr != nil || ev.CommitsErr != nil || ev.WorkflowErr != nil {
		t.Errorf("404/409 em recurso opcional não é erro de coleta: %v %v %v %v", ev.TreeErr, ev.ReadmeErr, ev.CommitsErr, ev.WorkflowErr)
	}
	if n := len(f.hitList()); n != 4 {
		t.Errorf("requisições = %d, queria 4: %q", n, f.hitList())
	}
	res := audit.Run(ev)
	if res.Score != 0 || len(res.Warnings) != 0 {
		t.Errorf("repo vazio: %d/100 com avisos %q; queria 0/100 sem avisos", res.Score, res.Warnings)
	}
	for _, ch := range res.Checks {
		if !ch.Audited {
			t.Errorf("repo vazio: %q veio não auditado — tudo é auditável (e está faltando)", ch.ID)
		}
	}
}
