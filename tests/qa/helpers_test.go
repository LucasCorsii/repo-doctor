package qa

// Suite adversarial (caixa-preta) do repo-doctor: só API exportada, só stdlib.
// Cada teste ataca uma promessa da SKILL.md/README; o comentário de uma linha acima dele diz qual.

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
	"github.com/LucasCorsii/repo-doctor/internal/github"
)

const (
	qaReadme    = "# Olá\n\nDemo: https://demo.vercel.app\n\n## Uso\n## Instalação\n## Decisões\n"
	qaWorkflow  = "steps:\n  - run: go test ./...\n"
	qaCommitMsg = "Adiciona validação de entrada no formulário"
)

// qaNow é o relógio injetado na Evidence pura; o push é de 15 dias antes (faixa de 15 pontos).
var qaNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// errBoom simula um recurso ilegível (rate limit, rede) numa Evidence montada à mão.
var errBoom = errors.New("recurso ilegível")

// ---- dados sintéticos ----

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

// fileJSON é a resposta da API de contents (readme e workflows).
func fileJSON(path, encoding, content string) string {
	b, _ := json.Marshal(map[string]any{"type": "file", "path": path, "encoding": encoding, "content": content})
	return string(b)
}

// treeJSON monta uma árvore de blobs (10 bytes cada) com os caminhos dados.
func treeJSON(paths ...string) string {
	entries := make([]map[string]any, 0, len(paths))
	for _, p := range paths {
		entries = append(entries, map[string]any{"path": p, "type": "blob", "size": 10})
	}
	b, _ := json.Marshal(map[string]any{"truncated": false, "tree": entries})
	return string(b)
}

// repoJSON é o corpo mínimo de /repos/o/r: sem descrição, topics, push nem licença (0 pontos neles).
func repoJSON(branch string) string {
	b, _ := json.Marshal(map[string]any{"full_name": "o/r", "default_branch": branch, "pushed_at": nil})
	return string(b)
}

func commitsJSON(n int, first string) string {
	list := make([]map[string]any, n)
	for i := range list {
		list[i] = map[string]any{"sha": fmt.Sprintf("sha-%d", i), "commit": map[string]string{"message": qaCommitMsg}}
	}
	if n > 0 {
		list[0]["commit"] = map[string]string{"message": first}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// ---- Evidence pura ----

func commits(n int) []audit.Commit {
	c := make([]audit.Commit, n)
	for i := range c {
		c[i].Commit.Message = qaCommitMsg
	}
	return c
}

// perfectEvidence pontua 100 — a base de onde cada ataque tira um pedaço.
func perfectEvidence() audit.Evidence {
	pushed := qaNow.Add(-15 * 24 * time.Hour)
	return audit.Evidence{
		Repo: audit.Repo{FullName: "o/r", Description: "CLI de exemplo", Topics: []string{"go", "cli", "devops"}, Language: "Go", PushedAt: &pushed, License: &audit.License{Key: "mit", SPDXID: "MIT"}, DefaultBranch: "main"},
		Tree: &audit.Tree{Entries: []audit.TreeEntry{
			{Path: "README.md", Type: "blob", Size: 10},
			{Path: "LICENSE", Type: "blob", Size: 10},
			{Path: ".github/workflows/ci.yml", Type: "blob", Size: 10},
			{Path: "main_test.go", Type: "blob", Size: 10},
		}},
		Readme: &audit.Readme{Path: "README.md", Content: qaReadme}, Commits: commits(10),
		Workflows: []audit.Workflow{{Path: ".github/workflows/ci.yml", Content: qaWorkflow}}, Now: qaNow,
	}
}

// withReadme troca o conteúdo do README (a homepage já vem vazia: o critério de deploy cai no README).
func withReadme(content string) audit.Evidence {
	ev := perfectEvidence()
	ev.Readme.Content = content
	return ev
}

func checkByID(t *testing.T, checks []audit.Check, id string) audit.Check {
	t.Helper()
	for _, c := range checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("critério %q ausente em %+v", id, checks)
	return audit.Check{}
}

// noPanic falha o teste — em vez de derrubar o binário de teste — se fn entrar em pânico.
func noPanic(t *testing.T, label string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: pânico: %v", label, r)
		}
	}()
	fn()
}

// ---- GitHub falso ----

// ghReply é uma resposta forçada para um caminho (status 0 = 200).
type ghReply struct {
	status int
	body   string
	header map[string]string
}

// rl é o rate limit primário do GitHub: 403 com a cota esgotada.
func rl() ghReply {
	return ghReply{status: http.StatusForbidden, header: map[string]string{"X-RateLimit-Remaining": "0"}, body: `{"message":"API rate limit exceeded"}`}
}

// fakeGH imita a REST do GitHub para o/r e registra cada requisição.
type fakeGH struct {
	mu     sync.Mutex
	hits   []string // "MÉTODO /caminho?query", com o caminho escapado como na requisição
	routes map[string]ghReply
}

func (f *fakeGH) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits = append(f.hits, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if rp, ok := f.routes[r.URL.Path]; ok {
		for k, v := range rp.header {
			w.Header().Set(k, v)
		}
		if rp.status != 0 {
			w.WriteHeader(rp.status)
		}
		fmt.Fprint(w, rp.body)
		return
	}
	body, ok := defaultBody(r.URL.Path)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"message":"Not Found"}`)
		return
	}
	fmt.Fprint(w, body)
}

func (f *fakeGH) hitList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.hits...)
}

func (f *fakeGH) hitCount(substr string) int {
	n := 0
	for _, h := range f.hitList() {
		if strings.Contains(h, substr) {
			n++
		}
	}
	return n
}

// defaultBody serve o repositório "perfeito" de perfectEvidence; pushed_at é "agora" para o
// critério de atividade não depender da data do teste.
func defaultBody(path string) (string, bool) {
	switch path {
	case "/repos/o/r":
		return fmt.Sprintf(`{"full_name":"o/r","description":"CLI de exemplo","homepage":"","topics":["go","cli","devops"],"language":"Go","pushed_at":%q,"license":{"key":"mit","spdx_id":"MIT"},"default_branch":"main"}`,
			time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)), true
	case "/repos/o/r/git/trees/main":
		return treeJSON("README.md", "LICENSE", ".github/workflows/ci.yml", "main_test.go"), true
	case "/repos/o/r/readme":
		return fileJSON("README.md", "base64", b64(qaReadme)), true
	case "/repos/o/r/commits":
		return commitsJSON(10, qaCommitMsg), true
	case "/repos/o/r/contents/.github/workflows/ci.yml":
		return fileJSON(".github/workflows/ci.yml", "base64", b64(qaWorkflow)), true
	}
	return "", false
}

func newFake(t *testing.T, token string) (*github.Client, *fakeGH) {
	t.Helper()
	f := &fakeGH{routes: map[string]ghReply{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return github.New(github.Config{BaseURL: srv.URL, Token: token, Client: srv.Client()}), f
}

func collect(t *testing.T, c *github.Client) audit.Evidence {
	t.Helper()
	ev, err := c.Collect(context.Background(), "o", "r")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	return ev
}

// routeWorkflows serve uma árvore com n workflows (wf-1.yml … wf-n.yml), todos com o conteúdo dado.
func routeWorkflows(f *fakeGH, n int, content string) {
	var paths []string
	for i := 1; i <= n; i++ {
		paths = append(paths, fmt.Sprintf(".github/workflows/wf-%d.yml", i))
	}
	entries := append([]string{"README.md", "LICENSE", "main_test.go"}, paths...)
	f.routes["/repos/o/r/git/trees/main"] = ghReply{body: treeJSON(entries...)}
	for _, p := range paths {
		f.routes["/repos/o/r/contents/"+p] = ghReply{body: fileJSON(p, "base64", b64(content))}
	}
}
