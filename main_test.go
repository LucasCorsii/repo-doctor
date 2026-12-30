package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
	"github.com/LucasCorsii/repo-doctor/internal/github"
)

// ---- fake do GitHub: mesma REST, JSON sintético, sem rede ----

// fakeGitHub serve a REST do GitHub para o repositório lucas/proj.
// pushed_at é "hoje" para o critério de atividade não depender da data do teste.
type fakeGitHub struct {
	mu      sync.Mutex
	hits    int
	replies map[string]int // caminho → status forçado (403 vem com a cota esgotada)
	pushed  time.Time
}

// wantScore é o score do repositório de exemplo: só Deploy/demo falha (−15).
const wantScore = 85

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits++
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	if s, ok := f.replies[r.URL.Path]; ok {
		if s == http.StatusForbidden {
			w.Header().Set("X-RateLimit-Remaining", "0")
		}
		w.WriteHeader(s)
		fmt.Fprint(w, `{"message":"fake"}`)
		return
	}
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	switch r.URL.Path {
	case "/repos/lucas/proj":
		write(map[string]any{
			"full_name": "lucas/proj", "description": "CLI de exemplo", "homepage": "",
			"topics": []string{"go", "cli", "devops"}, "language": "Go",
			"pushed_at": f.pushed.Format(time.RFC3339), "license": map[string]string{"key": "mit", "spdx_id": "MIT"},
			"default_branch": "main",
		})
	case "/repos/lucas/proj/git/trees/main":
		write(audit.Tree{Entries: []audit.TreeEntry{
			{Path: ".github/workflows/ci.yml", Type: "blob", Size: 10},
			{Path: "main_test.go", Type: "blob", Size: 10},
			{Path: "README.md", Type: "blob", Size: 10},
			{Path: "LICENSE", Type: "blob", Size: 10},
		}})
	case "/repos/lucas/proj/readme":
		write(map[string]any{"path": "README.md", "encoding": "base64",
			"content": b64("# Projeto\n\n## Uso\n## Instalação\n## Licença\n\nRepo: https://github.com/lucas/proj\n")})
	case "/repos/lucas/proj/commits":
		commits := make([]map[string]any, 10)
		for i := range commits {
			commits[i] = map[string]any{"sha": fmt.Sprint(i), "commit": map[string]string{"message": "Adiciona flag --json ao comando check"}}
		}
		write(commits)
	case "/repos/lucas/proj/contents/.github/workflows/ci.yml":
		write(map[string]any{"encoding": "base64", "content": b64("steps:\n  - run: go test ./...\n")})
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"message":"Not Found"}`)
	}
}

type harness struct {
	fake       *fakeGitHub
	opts       Options
	out, errSB bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	h := &harness{fake: &fakeGitHub{replies: map[string]int{}, pushed: time.Now().Add(-2 * time.Hour)}}
	srv := httptest.NewServer(h.fake)
	t.Cleanup(srv.Close)
	h.opts = Options{Collector: github.New(github.Config{BaseURL: srv.URL, Client: srv.Client()})}
	return h
}

func (h *harness) run(args ...string) int {
	h.out.Reset()
	h.errSB.Reset()
	return run(args, &h.out, &h.errSB, h.opts)
}

func (h *harness) hits() int {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	return h.fake.hits
}

// ---- parseRef ----

func TestParseRef(t *testing.T) {
	tests := []struct {
		in        string
		wantOwner string
		wantName  string
	}{
		{"lucas/proj", "lucas", "proj"},
		{"  lucas/proj  ", "lucas", "proj"},
		{"lucas/proj.git", "lucas", "proj"},
		{"lucas/proj/", "lucas", "proj"},
		{"https://github.com/lucas/proj", "lucas", "proj"},
		{"https://github.com/lucas/proj.git", "lucas", "proj"},
		{"github.com/lucas/proj", "lucas", "proj"},
		{"LucasCorsii/repo-doctor", "LucasCorsii", "repo-doctor"},
	}
	for _, tt := range tests {
		got, err := parseRef(tt.in)
		if err != nil || got.Owner != tt.wantOwner || got.Name != tt.wantName {
			t.Errorf("parseRef(%q) = %+v, %v; queria %s/%s", tt.in, got, err, tt.wantOwner, tt.wantName)
		}
	}
}

func TestParseRefRejects(t *testing.T) {
	for _, in := range []string{
		"", "lucas", "lucas/proj/extra", "/proj", "lucas/", "lucas//", "lucas/..", "lucas/.",
		"https://gitlab.com/lucas/proj", "lucas/pro j", "lucas/../proj", "./proj", "../proj",
	} {
		if got, err := parseRef(in); err == nil {
			t.Errorf("parseRef(%q) deveria falhar, devolveu %+v", in, got)
		}
	}
}

// ---- uso / help ----

func TestRunHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}, {"check", "--help"}, {"check", "lucas/proj", "-h"}, {"badge", "-h"}} {
		var out, errSB bytes.Buffer
		if code := run(args, &out, &errSB, Options{}); code != 0 {
			t.Errorf("%v: exit %d, queria 0", args, code)
		}
		if !strings.Contains(out.String(), "repo-doctor check <owner/repo>") || errSB.Len() != 0 {
			t.Errorf("%v: uso incompleto ou stderr sujo: %q", args, errSB.String())
		}
	}
}

func TestRunUsageErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"sem comando", nil, "nenhum comando"},
		{"comando desconhecido", []string{"doctor"}, "comando desconhecido"},
		{"check sem ref", []string{"check"}, "exatamente 1 argumento"},
		{"ref inválida", []string{"check", "so-owner"}, "owner/repo"},
		{"flag desconhecida", []string{"check", "lucas/proj", "--jsonn"}, "not defined"},
		{"--out sem valor", []string{"badge", "lucas/proj", "--out"}, "argument"},
		{"dois argumentos", []string{"check", "lucas/proj", "outro/repo"}, "exatamente 1 argumento"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errSB bytes.Buffer
			// Collector nil de propósito: erro de uso não pode chegar à rede.
			if code := run(tt.args, &out, &errSB, Options{}); code != 1 {
				t.Errorf("exit = %d, queria 1", code)
			}
			if out.Len() != 0 || !strings.Contains(errSB.String(), tt.wantErr) || !strings.Contains(errSB.String(), "--help") {
				t.Errorf("stdout %q / stderr %q; stderr deveria conter %q e a dica de --help", out.String(), errSB.String(), tt.wantErr)
			}
		})
	}
}

// ---- check ponta a ponta: run → cliente real → httptest ----

func TestRunCheckEndToEnd(t *testing.T) {
	h := newHarness(t)
	if code := h.run("check", "lucas/proj"); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, h.errSB.String())
	}
	out := h.out.String()
	for _, want := range []string{
		"repo-doctor · lucas/proj", "85/100",
		"✓ README existe", "5/5 ", "README.md",
		"✓ CI roda testes", "ci.yml menciona testes",
		"✓ Arquivos de teste", "1 arquivo de teste (Go: *_test.go)",
		"✓ Tipo de licença", "MIT",
		"✓ Commits", "10+ commits",
		"✓ Atividade", "último push hoje",
		"✗ Deploy/demo", "0/15",
		"Maiores ganhos (por impacto)", "+15  Deploy/demo — Publique um demo",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("faltou %q no relatório:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Error("Color=false não deveria emitir ANSI")
	}
	if h.hits() != 5 {
		t.Errorf("requisições = %d, queria 5 (repo, árvore, README, commits, workflow)", h.hits())
	}
	if h.errSB.Len() != 0 {
		t.Errorf("stderr deveria estar vazio: %q", h.errSB.String())
	}
}

func TestRunCheckJSONFlagAfterPositional(t *testing.T) {
	for _, args := range [][]string{{"check", "lucas/proj", "--json"}, {"check", "--json", "lucas/proj"}} {
		h := newHarness(t)
		if code := h.run(args...); code != 0 {
			t.Fatalf("%v: exit %d, stderr %s", args, code, h.errSB.String())
		}
		var res audit.Result
		if err := json.Unmarshal(h.out.Bytes(), &res); err != nil {
			t.Fatalf("%v: JSON inválido: %v\n%s", args, err, h.out.String())
		}
		if res.Repo != "lucas/proj" || res.Score != wantScore || res.Color != audit.ColorGreen {
			t.Errorf("%v: resultado = %+v", args, res)
		}
		if len(res.Checks) != 14 || len(res.Gains) != 1 || len(res.Warnings) != 0 {
			t.Errorf("%v: checks/gains/warnings = %d/%d/%d", args, len(res.Checks), len(res.Gains), len(res.Warnings))
		}
		if res.CheckedAt.IsZero() {
			t.Error("checked_at deveria estar preenchido")
		}
		if !strings.Contains(h.out.String(), `"warnings": []`) {
			t.Errorf("%v: warnings vazio deveria sair como [] (não null): %s", args, h.out.String())
		}
	}
}

func TestRunCheckNotFound(t *testing.T) {
	h := newHarness(t)
	h.fake.replies["/repos/lucas/proj"] = http.StatusNotFound
	if code := h.run("check", "lucas/proj"); code != 1 {
		t.Fatalf("exit = %d, queria 1", code)
	}
	if h.out.Len() != 0 || !strings.Contains(h.errSB.String(), "não encontrado") {
		t.Errorf("stdout %q / stderr %q", h.out.String(), h.errSB.String())
	}
}

// Rate limit no meio do caminho: o relatório sai, diz o que não auditou e não inventa nota.
func TestRunCheckRateLimitedIsHonest(t *testing.T) {
	h := newHarness(t)
	h.fake.replies["/repos/lucas/proj/git/trees/main"] = http.StatusForbidden
	if code := h.run("check", "lucas/proj"); code != 0 {
		t.Fatalf("exit = %d, queria 0: %s", code, h.errSB.String())
	}
	out := h.out.String()
	// Só o que vem do próprio repo conta: descrição 5 + topics 5 + tipo de licença 5 + atividade 15.
	for _, want := range []string{"30/100", "Avisos", "limite de requisições", "não foram auditados e pontuam 0", "? README", "? CI"} {
		if !strings.Contains(out, want) {
			t.Errorf("faltou %q no relatório:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Maiores ganhos") {
		t.Error("sem critérios auditados faltando pontos, não deveria haver ganhos")
	}
	if h.hits() != 2 {
		t.Errorf("deveria parar no rate limit (2 requisições), fez %d", h.hits())
	}
}

// ---- badge ----

func TestRunBadgeToStdout(t *testing.T) {
	h := newHarness(t)
	if code := h.run("badge", "lucas/proj"); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, h.errSB.String())
	}
	if !strings.HasPrefix(h.out.String(), "<svg") || !strings.Contains(h.out.String(), ">85/100<") || !strings.Contains(h.out.String(), `fill="#4c1"`) {
		t.Errorf("SVG inesperado: %s", h.out.String())
	}
	if h.errSB.Len() != 0 {
		t.Errorf("stdout deveria ter só o SVG e stderr ficar vazio: %q", h.errSB.String())
	}
}

func TestRunBadgeToFile(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(t.TempDir(), "badge.svg")
	if code := h.run("badge", "lucas/proj", "--out", path); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, h.errSB.String())
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), "<svg") {
		t.Errorf("arquivo do badge = %q, %v", data, err)
	}
	if h.out.Len() != 0 {
		t.Errorf("com --out o stdout deveria ficar vazio, veio %q", h.out.String())
	}
	if !strings.Contains(h.errSB.String(), "badge salvo em "+path) {
		t.Errorf("stderr deveria confirmar o caminho: %q", h.errSB.String())
	}
}

func TestRunBadgeWarnsOnStderrWhenNotAudited(t *testing.T) {
	h := newHarness(t)
	h.fake.replies["/repos/lucas/proj/git/trees/main"] = http.StatusForbidden
	if code := h.run("badge", "lucas/proj", "--out", filepath.Join(t.TempDir(), "b.svg")); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.errSB.String(), "aviso:") || !strings.Contains(h.errSB.String(), "limite de requisições") {
		t.Errorf("stderr deveria levar o aviso: %q", h.errSB.String())
	}
}

// O aviso do badge embute caminhos vindos da árvore do repositório: também passa por Clean.
func TestRunBadgeWarningsOnStderrAreCleaned(t *testing.T) {
	poisoned := errors.New(".github/workflows/ci\x1b[2J.yml: falhou")
	var out, errSB bytes.Buffer
	opts := Options{Collector: stubCollector{ev: audit.Evidence{
		Now: time.Now(), Repo: audit.Repo{FullName: "a/b"}, WorkflowErr: poisoned,
	}}}
	if code := run([]string{"badge", "a/b"}, &out, &errSB, opts); code != 0 {
		t.Fatalf("exit %d: %s", code, errSB.String())
	}
	if strings.Contains(errSB.String(), "\x1b") || !strings.Contains(errSB.String(), "ci [2J.yml") {
		t.Errorf("stderr do badge deveria ter o aviso sem ESC: %q", errSB.String())
	}
}

// ---- injeção de Collector: main depende da interface, não da rede ----

type stubCollector struct {
	ev  audit.Evidence
	err error
}

func (s stubCollector) Collect(context.Context, string, string) (audit.Evidence, error) {
	return s.ev, s.err
}

func TestRunWithInjectedCollector(t *testing.T) {
	pushed := time.Now().Add(-time.Hour)
	ev := audit.Evidence{Now: time.Now(), Repo: audit.Repo{FullName: "a/b", Description: "x", PushedAt: &pushed}}

	var out, errSB bytes.Buffer
	if code := run([]string{"check", "a/b"}, &out, &errSB, Options{Collector: stubCollector{ev: ev}}); code != 0 {
		t.Fatalf("exit %d: %s", code, errSB.String())
	}
	// descrição 5 + atividade 15; todo o resto está faltando, mas auditado.
	if !strings.Contains(out.String(), "20/100") || !strings.Contains(out.String(), "a/b") {
		t.Errorf("relatório inesperado:\n%s", out.String())
	}

	out.Reset()
	if code := run([]string{"check", "a/b"}, &out, &errSB, Options{Collector: stubCollector{err: errors.New("falhou")}}); code != 1 {
		t.Errorf("erro do collector deveria virar exit 1, veio %d", code)
	}
	if !strings.Contains(errSB.String(), "falhou") {
		t.Errorf("stderr deveria ter o erro: %q", errSB.String())
	}
}
