package audit

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func daysAgo(d int) *time.Time {
	t := now.Add(-time.Duration(d) * 24 * time.Hour)
	return &t
}

// perfectEvidence é um repositório que pontua 100 — a base de onde cada teste tira um pedaço.
func perfectEvidence() Evidence {
	commits := make([]Commit, 10)
	for i := range commits {
		commits[i].Commit.Message = "Adiciona validação de entrada no formulário"
	}
	return Evidence{
		Repo: Repo{
			FullName: "lucas/proj", Description: "CLI de exemplo", Topics: []string{"go", "cli", "devops"},
			Language: "Go", PushedAt: daysAgo(5), License: &License{Key: "mit", SPDXID: "MIT"}, DefaultBranch: "main",
		},
		Tree: &Tree{Entries: []TreeEntry{
			{Path: "README.md", Type: "blob", Size: 100},
			{Path: "LICENSE", Type: "blob", Size: 1000},
			{Path: ".github/workflows/ci.yml", Type: "blob", Size: 300},
			{Path: "main.go", Type: "blob", Size: 500},
			{Path: "main_test.go", Type: "blob", Size: 300},
		}},
		Readme:    &Readme{Path: "README.md", Content: "# Projeto\n\nDemo: https://demo.vercel.app\n\n## Instalação\n## Uso\n## Decisões\n"},
		Commits:   commits,
		Workflows: []Workflow{{Path: ".github/workflows/ci.yml", Content: "steps:\n  - run: go test ./..."}},
		Now:       now,
	}
}

func byID(t *testing.T, checks []Check, id string) Check {
	t.Helper()
	for _, c := range checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("critério %q não encontrado em %v", id, checks)
	return Check{}
}

// ---- README ----

func TestReadmeChecks(t *testing.T) {
	tests := []struct {
		name        string
		readme      *Readme
		err         error
		wantPoints  int
		wantChecks  int
		wantAudited bool
		wantHint    string
	}{
		{"ausente: um critério só, 0 de 15, com dica", nil, nil, 0, 1, true, "README.md"},
		{"indisponível: não auditado e sem dica", nil, errors.New("rate limit"), 0, 1, false, ""},
		{"completo: 15 em 3 critérios", &Readme{Path: "README.md", Content: "## A\n## B\n## C\nhttps://x.dev"}, nil, 15, 3, true, ""},
		{"sem link e com 2 seções: só a existência", &Readme{Path: "README.md", Content: "## A\n## B"}, nil, 5, 3, true, "link"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := readmeChecks(Evidence{Readme: tt.readme, ReadmeErr: tt.err})
			if len(got) != tt.wantChecks {
				t.Fatalf("checks = %d, queria %d", len(got), tt.wantChecks)
			}
			if Total(got) != tt.wantPoints {
				t.Errorf("pontos = %d, queria %d", Total(got), tt.wantPoints)
			}
			for _, c := range got {
				if c.Audited != tt.wantAudited {
					t.Errorf("%s: audited = %v, queria %v", c.ID, c.Audited, tt.wantAudited)
				}
				if tt.wantHint == "" && c.Hint != "" {
					t.Errorf("%s: hint inesperado %q", c.ID, c.Hint)
				}
			}
			var hints string
			for _, c := range got {
				hints += c.Hint + "\n"
			}
			if tt.wantHint != "" && !strings.Contains(hints, tt.wantHint) {
				t.Errorf("hints = %q, deveriam conter %q", hints, tt.wantHint)
			}
		})
	}
}

func TestLinksIgnoresImagesAndPunctuation(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"link markdown", "[demo](https://demo.vercel.app)", []string{"https://demo.vercel.app"}},
		{"badge é imagem, só o link de fora conta", "[![Go](https://img.shields.io/badge/Go-1.23-00ADD8)](https://github.com/x/y)", []string{"https://github.com/x/y"}},
		{"img html é ignorado", `<img src="https://x.com/a.png">`, nil},
		{"img html em maiúsculas também", `<IMG SRC="https://x.com/a.png">`, nil},
		{"alt com um nível de colchetes continua sendo imagem", `![um[alt]com colchetes](https://x.com/a.png)`, nil},
		{"imagem com colchetes e link por fora", `[![x [y]](https://x.com/a.png)](https://x.dev)`, []string{"https://x.dev"}},
		{"imagem com parênteses na URL", `![x](https://a.com/f_(b).png)`, nil},
		{"ponto final não faz parte", "Veja https://x.com/docs.", []string{"https://x.com/docs"}},
		{"sem repetição", "https://a.com e de novo https://a.com", []string{"https://a.com"}},
		{"entre parênteses", "(docs em https://a.com/x)", []string{"https://a.com/x"}},
		{"só texto", "nada aqui", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := links(tt.in)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("links = %q, queria %q", got, tt.want)
			}
		})
	}
}

func TestH2Count(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"## A\n## B\n### C\n# D\n## E", 3},
		{"##Sem espaço não é título", 0},
		{"## Fechado ##", 1},
		{"texto no meio ## A", 0},
		{"", 0},
		{"## A\r\n## B\r\n", 2},
		{"   ## A\n ## B\n## C", 3},     // até 3 espaços de indentação é título
		{"    ## A\n    ## B\n## C", 1}, // 4 espaços é bloco de código
	}
	for _, tt := range tests {
		if got := len(h2Re.FindAllString(tt.in, -1)); got != tt.want {
			t.Errorf("%q: %d seções, queria %d", tt.in, got, tt.want)
		}
	}
}

// ---- Licença ----

func TestLicenseFileName(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{"LICENSE", []string{"LICENSE"}, "LICENSE"},
		{"LICENSE.md", []string{"readme.md", "LICENSE.md"}, "LICENSE.md"},
		{"LICENCE britânico, minúsculo", []string{"licence.txt"}, "licence.txt"},
		{"fora da raiz não conta", []string{"docs/LICENSE", "LICENSES/MIT.txt"}, ""},
		{"extensão não listada não conta", []string{"LICENSE.yaml"}, ""},
		{"árvore nil", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := &Tree{}
			for _, p := range tt.paths {
				tree.Entries = append(tree.Entries, TreeEntry{Path: p, Type: "blob", Size: 10})
			}
			if got := LicenseFileName(tree); got != tt.want {
				t.Errorf("LicenseFileName = %q, queria %q", got, tt.want)
			}
		})
	}
}

func TestLicenseChecks(t *testing.T) {
	tests := []struct {
		name        string
		tree        *Tree
		treeErr     error
		license     *License
		wantFile    int
		wantType    int
		fileAudited bool
	}{
		{"arquivo + MIT", &Tree{Entries: []TreeEntry{{Path: "LICENSE", Type: "blob"}}}, nil, &License{SPDXID: "MIT"}, 5, 5, true},
		{"só o arquivo (texto próprio)", &Tree{Entries: []TreeEntry{{Path: "LICENSE", Type: "blob"}}}, nil, nil, 5, 0, true},
		{"só o tipo detectado (licença em subpasta)", &Tree{}, nil, &License{SPDXID: "Apache-2.0"}, 0, 5, true},
		{"NOASSERTION não é tipo reconhecido", &Tree{}, nil, &License{Key: "other", SPDXID: "NOASSERTION"}, 0, 0, true},
		{"árvore indisponível: arquivo não auditado, tipo sim", nil, errors.New("rate limit"), &License{SPDXID: "MIT"}, 0, 5, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := licenseChecks(Evidence{Tree: tt.tree, TreeErr: tt.treeErr, Repo: Repo{License: tt.license}})
			file, typ := byID(t, got, "license_file"), byID(t, got, "license_type")
			if file.Points != tt.wantFile || typ.Points != tt.wantType {
				t.Errorf("pontos arquivo/tipo = %d/%d, queria %d/%d", file.Points, typ.Points, tt.wantFile, tt.wantType)
			}
			if file.Audited != tt.fileAudited || !typ.Audited {
				t.Errorf("audited arquivo/tipo = %v/%v", file.Audited, typ.Audited)
			}
		})
	}
}

// ---- CI ----

func TestWorkflowPaths(t *testing.T) {
	tests := []struct {
		name  string
		entry TreeEntry
		want  bool
	}{
		{"yml na pasta", TreeEntry{Path: ".github/workflows/ci.yml", Type: "blob", Size: 10}, true},
		{"yaml na pasta", TreeEntry{Path: ".github/workflows/Deploy.YAML", Type: "blob", Size: 10}, true},
		{"vazio não conta", TreeEntry{Path: ".github/workflows/ci.yml", Type: "blob", Size: 0}, false},
		{"markdown não é workflow", TreeEntry{Path: ".github/workflows/README.md", Type: "blob", Size: 10}, false},
		{"subpasta não executa", TreeEntry{Path: ".github/workflows/sub/ci.yml", Type: "blob", Size: 10}, false},
		{"fora da pasta", TreeEntry{Path: "ci.yml", Type: "blob", Size: 10}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WorkflowPaths(&Tree{Entries: []TreeEntry{tt.entry}})
			if (len(got) == 1) != tt.want {
				t.Errorf("WorkflowPaths = %q, queria contar=%v", got, tt.want)
			}
		})
	}
	if WorkflowPaths(nil) != nil {
		t.Error("árvore nil deveria devolver nil")
	}
}

func TestCIChecks(t *testing.T) {
	tests := []struct {
		name     string
		tree     *Tree
		treeErr  error
		want     int
		audited  bool
		wantText string
	}{
		{"com workflow", &Tree{Entries: []TreeEntry{{Path: ".github/workflows/ci.yml", Type: "blob", Size: 5}, {Path: ".github/workflows/deploy.yaml", Type: "blob", Size: 5}}}, nil, 10, true, "2 workflows: ci.yml, deploy.yaml"},
		{"sem workflow", &Tree{}, nil, 0, true, "nenhum workflow"},
		{"indisponível", nil, errors.New("rate limit"), 0, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := byID(t, ciChecks(Evidence{Tree: tt.tree, TreeErr: tt.treeErr}), "ci")
			if got.Points != tt.want || got.Audited != tt.audited {
				t.Errorf("pontos/audited = %d/%v, queria %d/%v", got.Points, got.Audited, tt.want, tt.audited)
			}
			if !strings.Contains(got.Detail, tt.wantText) {
				t.Errorf("detail = %q, deveria conter %q", got.Detail, tt.wantText)
			}
		})
	}
}

// ---- Testes ----

func TestCountTestFiles(t *testing.T) {
	tests := []struct {
		name  string
		lang  string
		paths []string
		want  int
	}{
		{"Go: *_test.go", "Go", []string{"a_test.go", "b.go", "pkg/c_test.go", "a_test.go.bak"}, 2},
		{"JS/TS: *.test.* e *.spec.* (source map e .d.ts não contam)", "TypeScript", []string{"a.test.ts", "b.spec.tsx", "c.ts", "a.test.ts.map", "a.test.d.ts"}, 2},
		{"JS/TS: pasta test(s)/", "JavaScript", []string{"src/tests/a.js", "test/b.js", "src/a.js"}, 2},
		{"Python: test_*.py", "Python", []string{"tests/test_a.py", "tests/test_b.py", "tests/helper.py", "test_c.py"}, 3},
		{"node_modules, vendor e testdata são ignorados", "Go", []string{"node_modules/x/x_test.go", "vendor/y_test.go", "testdata/fixtures/a_test.go", "pkg/a_test.go"}, 1},
		{"linguagem fora do MVP: heurística genérica", "Rust", []string{"src/lib.rs", "tests/integration.rs", "src/specs/a_spec.rs"}, 2},
		{"sem linguagem", "", []string{"README.md"}, 0},
		{"árvore nil", "Go", nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := &Tree{}
			for _, p := range tt.paths {
				tree.Entries = append(tree.Entries, TreeEntry{Path: p, Type: "blob", Size: 10})
			}
			if got := CountTestFiles(tt.lang, tree); got != tt.want {
				t.Errorf("CountTestFiles = %d, queria %d", got, tt.want)
			}
		})
	}
}

func TestWorkflowMentionsTest(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"run: go test ./...", true},
		{"run: npm test", true},
		{"run: pytest", true},
		{"name: unit-tests", true},
		{"run: ./run_tests.sh", true},
		{"uses: actions/setup-go@v7", false},
		{"uses: actions/setup-node@v7 # latest", false}, // "latest" contém "test"
		{"run: npm run build", false},
		{"run: echo contest", false},
	}
	for _, tt := range tests {
		if got := WorkflowMentionsTest(tt.in); got != tt.want {
			t.Errorf("WorkflowMentionsTest(%q) = %v, queria %v", tt.in, got, tt.want)
		}
	}
}

func TestTestChecks(t *testing.T) {
	tests := []struct {
		name      string
		tree      *Tree
		treeErr   error
		wfs       []Workflow
		wfErr     error
		wantFiles int
		wantCI    int
		ciAudited bool
	}{
		{"testes + CI roda testes", &Tree{Entries: []TreeEntry{{Path: "a_test.go", Type: "blob"}}}, nil, []Workflow{{Content: "go test ./..."}}, nil, 10, 5, true},
		{"testes, mas CI não menciona", &Tree{Entries: []TreeEntry{{Path: "a_test.go", Type: "blob"}}}, nil, []Workflow{{Content: "npm run build"}}, nil, 10, 0, true},
		{"sem workflows: auditado como 0", &Tree{}, nil, nil, nil, 0, 0, true},
		{"workflow não lido: não auditado", &Tree{}, nil, nil, errors.New("rate limit"), 0, 0, false},
		{"árvore indisponível: ambos não auditados", nil, errors.New("rate limit"), nil, nil, 0, 0, false},
		{"um workflow lido menciona testes mesmo com outro faltando", &Tree{}, nil, []Workflow{{Path: ".github/workflows/ci.yml", Content: "go test ./..."}}, errors.New("x: rate limit"), 0, 5, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := Evidence{Repo: Repo{Language: "Go"}, Tree: tt.tree, TreeErr: tt.treeErr, Workflows: tt.wfs, WorkflowErr: tt.wfErr}
			got := testChecks(ev)
			files, ci := byID(t, got, "test_files"), byID(t, got, "ci_tests")
			if files.Points != tt.wantFiles || ci.Points != tt.wantCI || ci.Audited != tt.ciAudited {
				t.Errorf("arquivos/CI = %d/%d (audited=%v), queria %d/%d (audited=%v)",
					files.Points, ci.Points, ci.Audited, tt.wantFiles, tt.wantCI, tt.ciAudited)
			}
		})
	}
}

// ---- Descrição + topics ----

func TestMetaChecks(t *testing.T) {
	tests := []struct {
		name     string
		desc     string
		topics   []string
		wantDesc int
		wantTop  int
	}{
		{"completo", "CLI de teste", []string{"a", "b", "c"}, 5, 5},
		{"descrição só com espaços é vazia", "   ", []string{"a", "b", "c"}, 0, 5},
		{"2 topics não bastam", "CLI", []string{"a", "b"}, 5, 0},
		{"sem topics", "CLI", nil, 5, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := metaChecks(Evidence{Repo: Repo{Description: tt.desc, Topics: tt.topics}})
			if byID(t, got, "description").Points != tt.wantDesc || byID(t, got, "topics").Points != tt.wantTop {
				t.Errorf("pontos = %d/%d, queria %d/%d", byID(t, got, "description").Points, byID(t, got, "topics").Points, tt.wantDesc, tt.wantTop)
			}
		})
	}
}

// ---- Commits ----

func TestIsDescriptiveCommit(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"Corrige a validação do token", true},
		{"abcdefghijklmno", true}, // exatamente 15
		{"abcdefghijklmn", false}, // 14
		{"update", false},
		{"fix", false},
		{"Update.", false},
		{"Merge pull request #12 from lucas/feat", true},
		{"", false},
	}
	for _, tt := range tests {
		if got := IsDescriptiveCommit(tt.in); got != tt.want {
			t.Errorf("IsDescriptiveCommit(%q) = %v, queria %v", tt.in, got, tt.want)
		}
	}
}

func TestCommitChecks(t *testing.T) {
	tests := []struct {
		name      string
		commits   []Commit
		err       error
		wantCount int
		wantMsg   int
		audited   bool
	}{
		{"10 commits e mensagem descritiva", commits(10, "Adiciona relatório em JSON"), nil, 5, 5, true},
		{"9 commits", commits(9, "Adiciona relatório em JSON"), nil, 0, 5, true},
		{"última mensagem vaga", commits(10, "update"), nil, 5, 0, true},
		{"sem commits", nil, nil, 0, 0, true},
		{"histórico indisponível", nil, errors.New("rate limit"), 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := commitChecks(Evidence{Commits: tt.commits, CommitsErr: tt.err})
			count, msg := byID(t, got, "commit_count"), byID(t, got, "commit_message")
			if count.Points != tt.wantCount || msg.Points != tt.wantMsg || count.Audited != tt.audited || msg.Audited != tt.audited {
				t.Errorf("count/msg = %d/%d (audited %v/%v), queria %d/%d (audited %v)",
					count.Points, msg.Points, count.Audited, msg.Audited, tt.wantCount, tt.wantMsg, tt.audited)
			}
		})
	}
}

// commits gera n commits; o primeiro (mais recente) leva a mensagem msg.
func commits(n int, msg string) []Commit {
	c := make([]Commit, n)
	for i := range c {
		c[i].Commit.Message = "Mensagem descritiva de exemplo"
	}
	if n > 0 {
		c[0].Commit.Message = msg
	}
	return c
}

// ---- Atividade ----

func TestActivityPoints(t *testing.T) {
	tests := []struct {
		since time.Duration
		want  int
	}{
		{0, 15},
		{-time.Hour, 15}, // relógio adiantado: não pune
		{30*24*time.Hour - time.Nanosecond, 15},
		{30 * 24 * time.Hour, 10},
		{90*24*time.Hour - time.Nanosecond, 10},
		{90 * 24 * time.Hour, 5},
		{365*24*time.Hour - time.Nanosecond, 5},
		{365 * 24 * time.Hour, 0},
		{10 * 365 * 24 * time.Hour, 0},
	}
	for _, tt := range tests {
		if got := ActivityPoints(tt.since); got != tt.want {
			t.Errorf("ActivityPoints(%v) = %d, queria %d", tt.since, got, tt.want)
		}
	}
}

func TestActivityChecks(t *testing.T) {
	ev := Evidence{Now: now}
	ev.Repo.PushedAt = daysAgo(10)
	if got := byID(t, activityChecks(ev), "activity"); got.Points != 15 || got.Detail != "último push há 10 dias" {
		t.Errorf("10 dias: %+v", got)
	}
	ev.Repo.PushedAt = daysAgo(200)
	if got := byID(t, activityChecks(ev), "activity"); got.Points != 5 || got.Hint == "" {
		t.Errorf("200 dias: %+v", got)
	}
	ev.Repo.PushedAt = nil
	if got := byID(t, activityChecks(ev), "activity"); got.Points != 0 || !got.Audited {
		t.Errorf("sem push: %+v", got)
	}
}

// ---- Deploy/demo ----

func TestIsDeployHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"projeto.vercel.app", true},
		{"vercel.app", true},
		{"lucascorsii.github.io", true},
		{"x.up.railway.app", true},
		{"projeto.netlify.app", true},
		{"api.onrender.com", true},
		{"notvercel.app", false},
		{"vercel.app.evil.com", false},
		{"github.io", true},
	}
	for _, tt := range tests {
		if got := IsDeployHost(tt.host); got != tt.want {
			t.Errorf("IsDeployHost(%q) = %v, queria %v", tt.host, got, tt.want)
		}
	}
}

func TestDeployChecks(t *testing.T) {
	tests := []struct {
		name      string
		homepage  string
		readme    *Readme
		readmeErr error
		want      int
		audited   bool
		wantText  string
	}{
		{"homepage vence", "https://qualquer.site", &Readme{Content: "nada"}, nil, 15, true, "homepage"},
		{"link de deploy no README", "", &Readme{Content: "Demo: [aqui](https://proj.vercel.app/)"}, nil, 15, true, "proj.vercel.app"},
		{"link comum não conta", "", &Readme{Content: "Repo: https://github.com/x/y"}, nil, 0, true, ""},
		{"sem README e sem homepage", "", nil, nil, 0, true, ""},
		{"README indisponível sem homepage", "", nil, errors.New("rate limit"), 0, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := byID(t, deployChecks(Evidence{Repo: Repo{Homepage: tt.homepage}, Readme: tt.readme, ReadmeErr: tt.readmeErr}), "deploy")
			if got.Points != tt.want || got.Audited != tt.audited {
				t.Errorf("pontos/audited = %d/%v, queria %d/%v", got.Points, got.Audited, tt.want, tt.audited)
			}
			if !strings.Contains(got.Detail, tt.wantText) {
				t.Errorf("detail = %q, deveria conter %q", got.Detail, tt.wantText)
			}
		})
	}
}

// ---- avisos ----

func TestWarnings(t *testing.T) {
	// Um mesmo erro em vários recursos vira uma linha só, nomeando todos — e a frase sobre
	// critérios não auditados só aparece quando algum de fato ficou assim.
	unaudited := []Check{{ID: "ci", Audited: false}, {ID: "readme", Audited: true}}
	same := errors.New("rate limit")
	got := warnings(Evidence{TreeErr: same, CommitsErr: same, Tree: &Tree{Truncated: true}}, unaudited)
	if len(got) != 2 {
		t.Fatalf("avisos = %d, queria 2 (erro agrupado + truncada): %q", len(got), got)
	}
	for _, want := range []string{"árvore de arquivos", "histórico de commits", "rate limit", "não foram auditados e pontuam 0"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("aviso agrupado deveria conter %q: %q", want, got[0])
		}
	}
	if !strings.Contains(got[1], "truncada") {
		t.Errorf("segundo aviso deveria ser o da árvore truncada: %q", got[1])
	}

	// Tudo auditado: o aviso existe (o recurso faltou) mas não afirma o que não é verdade.
	got = warnings(Evidence{WorkflowErr: errors.New("teto de 5")}, []Check{{ID: "ci_tests", Audited: true}})
	if len(got) != 1 || !strings.Contains(got[0], "teto de 5") || strings.Contains(got[0], "não foram auditados") {
		t.Errorf("aviso sem critério não auditado deveria citar o motivo sem a frase final: %q", got)
	}

	// Erros diferentes continuam em linhas separadas; o mesmo erro se junta mesmo intercalado.
	got = warnings(Evidence{TreeErr: errors.New("a"), ReadmeErr: errors.New("b"), CommitsErr: errors.New("a")}, nil)
	if len(got) != 2 {
		t.Fatalf("avisos = %d, queria 2 (dois erros distintos): %q", len(got), got)
	}
	if !strings.Contains(got[0], "árvore de arquivos") || !strings.Contains(got[0], "histórico de commits") || !strings.Contains(got[0], "(a)") {
		t.Errorf("primeiro aviso deveria agrupar árvore e commits com o erro a: %q", got[0])
	}
	if !strings.Contains(got[1], "README") || !strings.Contains(got[1], "(b)") {
		t.Errorf("segundo aviso deveria ser o do README com o erro b: %q", got[1])
	}

	// Erros acumulados (errors.Join) viram uma linha só com "; ".
	joined := warnings(Evidence{WorkflowErr: errors.Join(errors.New("teto"), errors.New("wf-2: 500"))}, unaudited)
	if len(joined) != 1 || strings.Contains(joined[0], "\n") || !strings.Contains(joined[0], "teto; wf-2: 500") {
		t.Errorf("erros acumulados deveriam virar uma linha com '; ': %q", joined)
	}

	// Cenário misto: a frase sobre não auditados é por linha, não global — README em 500 derruba
	// o critério do README, mas o teto de workflows não derruba ci_tests se um dos lidos menciona teste.
	got = warnings(
		Evidence{ReadmeErr: errors.New("500"), WorkflowErr: errors.New("teto")},
		[]Check{{ID: "readme", Audited: false}, {ID: "ci_tests", Audited: true}},
	)
	if len(got) != 2 {
		t.Fatalf("avisos = %d, queria 2: %q", len(got), got)
	}
	if !strings.Contains(got[0], "README") || !strings.Contains(got[0], "não foram auditados") {
		t.Errorf("linha do README deveria levar a frase: %q", got[0])
	}
	if !strings.Contains(got[1], "workflows") || strings.Contains(got[1], "não foram auditados") {
		t.Errorf("linha do teto não deveria afirmar não auditado: %q", got[1])
	}

	none := warnings(Evidence{}, nil)
	if none == nil || len(none) != 0 {
		t.Errorf("sem erros deveria devolver fatia vazia (não nil) para o JSON sair []: %#v", none)
	}
}
