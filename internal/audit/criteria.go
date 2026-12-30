package audit

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Grupos de critérios. A tabela com os pesos está no README.
const (
	GroupReadme   = "README"
	GroupLicense  = "Licença"
	GroupCI       = "CI"
	GroupTests    = "Testes"
	GroupMeta     = "Descrição + topics"
	GroupCommits  = "Commits"
	GroupActivity = "Atividade"
	GroupDeploy   = "Deploy/demo"
)

// Pesos fixos do MVP. score_test.go garante que a soma dá 100.
const (
	WeightReadme   = 15
	WeightLicense  = 10
	WeightCI       = 10
	WeightTests    = 15
	WeightMeta     = 10
	WeightCommits  = 10
	WeightActivity = 15
	WeightDeploy   = 15
)

// Faixas do score e mínimos das heurísticas.
const (
	scoreGreen  = 80 // >= 80 é green; de 50 a 79 é yellow; abaixo de 50 é red
	scoreYellow = 50

	minReadmeSections = 3
	minTopics         = 3
	minCommits        = 10
	minCommitMsgRunes = 15
)

var (
	// Linhas que abrem uma seção de nível 2: até 3 espaços de indentação (CommonMark), espaço
	// depois do ## e texto — 4 espaços ou mais é bloco de código, não título.
	h2Re = regexp.MustCompile(`(?m)^ {0,3}##[ \t]+\S`)
	// Imagens markdown e <img>: são badges/screenshots, não links de demo. O alt aceita um
	// nível de colchetes (CommonMark permite aninhar); a tag HTML não diferencia maiúsculas.
	imageRe = regexp.MustCompile(`!\[(?:[^\][]|\[[^\][]*\])*\]\((?:[^()\s]|\([^()\s]*\))*\)|(?i:<img\b[^>]*>)`)
	// Links http(s) em qualquer posição (markdown, HTML ou texto puro).
	linkRe = regexp.MustCompile("https?://[^\\s<>\"'`]+")
	// "test"/"tests" como palavra (senão "latest" contaria) ou um runner conhecido.
	testMentionRe = regexp.MustCompile(`(?i)(^|[^a-z0-9])(tests?|pytest|jest|vitest|mocha|phpunit|rspec|ctest|testng|nunit|xunit|unittest|cypress|playwright)($|[^a-z0-9])`)
)

// licenseFiles são os nomes de arquivo na raiz, sem diferenciar maiúsculas, que contam como licença.
var licenseFiles = map[string]bool{
	"license": true, "licence": true,
	"license.md": true, "licence.md": true,
	"license.txt": true, "licence.txt": true,
}

// deployDomains são os domínios de deploy procurados no README (inclusive subdomínios).
var deployDomains = []string{"vercel.app", "netlify.app", "railway.app", "onrender.com", "github.io"}

// ignoredDirs são pastas ignoradas na busca por testes: código de terceiros e fixtures.
var ignoredDirs = []string{"node_modules", "vendor", "testdata"}

// vagueCommits são mensagens que, sozinhas, não descrevem nada.
var vagueCommits = map[string]bool{"update": true, "fix": true, "wip": true}

// Run avalia todos os critérios sobre a evidência coletada.
func Run(ev Evidence) Result {
	checks := slices.Concat(
		readmeChecks(ev), licenseChecks(ev), ciChecks(ev), testChecks(ev),
		metaChecks(ev), commitChecks(ev), activityChecks(ev), deployChecks(ev),
	)
	score := Total(checks)
	return Result{
		Repo:      ev.Repo.FullName,
		Score:     score,
		Color:     Color(score),
		Checks:    checks,
		Gains:     Gains(checks),
		Warnings:  warnings(ev, checks),
		CheckedAt: ev.Now.Truncate(time.Second), // sem nanossegundos: checked_at fica legível e estável no JSON
	}
}

// ---- construtores de Check ----

func pass(id, group, label string, max int, detail string) Check {
	return Check{ID: id, Group: group, Label: label, Max: max, Points: max, Detail: detail, Audited: true}
}

func miss(id, group, label string, max int, detail, hint string) Check {
	return Check{ID: id, Group: group, Label: label, Max: max, Detail: detail, Hint: hint, Audited: true}
}

// skip marca um critério como não auditado: pontua 0 e não entra nos ganhos.
func skip(id, group, label string, max int, detail string) Check {
	return Check{ID: id, Group: group, Label: label, Max: max, Detail: detail, Audited: false}
}

// ---- README (15): existe (5); link http(s) de demo/repo (5); >=3 seções ## (5) ----

func readmeChecks(ev Evidence) []Check {
	switch {
	case ev.ReadmeErr != nil:
		return []Check{skip("readme", GroupReadme, "README", WeightReadme, "não foi possível ler o README")}
	case ev.Readme == nil:
		return []Check{miss("readme", GroupReadme, "README", WeightReadme, "README ausente",
			"Crie um README.md com o que é o projeto, um link do demo e pelo menos 3 seções (##)")}
	}
	link := miss("readme_link", GroupReadme, "README com link http(s)", 5, "nenhum link http(s)",
		"Adicione um link para o demo ou para o projeto no README")
	if u, ok := firstLink(ev.Readme.Content); ok {
		link = pass("readme_link", GroupReadme, "README com link http(s)", 5, truncate(u, 60))
	}
	n := len(h2Re.FindAllString(ev.Readme.Content, -1))
	sections := miss("readme_sections", GroupReadme, "README com seções ##", 5,
		plural(n, "seção", "seções")+" ## (mínimo 3)",
		"Adicione pelo menos 3 seções com ## (ex.: o que é, como usar, decisões técnicas)")
	if n >= minReadmeSections {
		sections = pass("readme_sections", GroupReadme, "README com seções ##", 5, plural(n, "seção", "seções")+" ##")
	}
	return []Check{
		pass("readme_exists", GroupReadme, "README existe", 5, ev.Readme.Path),
		link,
		sections,
	}
}

// links devolve os links http(s) de um texto, sem repetição e ignorando imagens.
func links(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range linkRe.FindAllString(imageRe.ReplaceAllString(text, ""), -1) {
		// Pontuação que fecha o markdown/parágrafo não faz parte do link: `[demo](https://x.com/a)`.
		m = strings.TrimRight(m, ".,;:)")
		if m != "" && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

func firstLink(text string) (string, bool) {
	l := links(text)
	if len(l) == 0 {
		return "", false
	}
	return l[0], true
}

// ---- Licença (10): arquivo na raiz (5); tipo reconhecido pela API (5) ----

// LicenseFileName devolve o arquivo de licença que está na raiz da árvore ("" se não há).
func LicenseFileName(t *Tree) string {
	if t == nil {
		return ""
	}
	for _, e := range t.Entries {
		if e.Type == "blob" && !strings.Contains(e.Path, "/") && licenseFiles[strings.ToLower(e.Path)] {
			return e.Path
		}
	}
	return ""
}

// licenseSPDX devolve o identificador que o GitHub reconheceu ("" se não reconheceu).
func licenseSPDX(l *License) string {
	if l == nil || l.SPDXID == "" || l.SPDXID == "NOASSERTION" {
		return ""
	}
	return l.SPDXID
}

func licenseChecks(ev Evidence) []Check {
	var file Check
	switch name := LicenseFileName(ev.Tree); {
	case ev.TreeErr != nil:
		file = skip("license_file", GroupLicense, "Arquivo de licença", 5, "árvore de arquivos indisponível")
	case name != "":
		file = pass("license_file", GroupLicense, "Arquivo de licença", 5, name)
	default:
		file = miss("license_file", GroupLicense, "Arquivo de licença", 5, "nenhum LICENSE/LICENCE na raiz",
			"Adicione um arquivo LICENSE na raiz (ex.: o texto da MIT)")
	}

	var kind Check
	if id := licenseSPDX(ev.Repo.License); id != "" {
		kind = pass("license_type", GroupLicense, "Tipo de licença", 5, id)
	} else {
		kind = miss("license_type", GroupLicense, "Tipo de licença", 5, "GitHub não reconheceu o tipo",
			"Use o texto padrão de uma licença conhecida (MIT, Apache-2.0…) para o GitHub identificá-la")
	}
	return []Check{file, kind}
}

// ---- CI (10): >=1 workflow não vazio em .github/workflows/ ----

const workflowsDir = ".github/workflows/"

// WorkflowPaths devolve os workflows da árvore: .yml/.yaml diretos na pasta e não vazios.
func WorkflowPaths(t *Tree) []string {
	var out []string
	if t == nil {
		return out
	}
	for _, e := range t.Entries {
		if e.Type != "blob" || e.Size <= 0 || !strings.HasPrefix(e.Path, workflowsDir) {
			continue
		}
		name := strings.TrimPrefix(e.Path, workflowsDir)
		lower := strings.ToLower(name)
		// GitHub só executa arquivos diretos na pasta (não em subdiretórios).
		if !strings.Contains(name, "/") && (strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml")) {
			out = append(out, e.Path)
		}
	}
	return out
}

func baseName(path string) string {
	return path[strings.LastIndex(path, "/")+1:]
}

func ciChecks(ev Evidence) []Check {
	switch paths := WorkflowPaths(ev.Tree); {
	case ev.TreeErr != nil:
		return []Check{skip("ci", GroupCI, "CI", WeightCI, "árvore de arquivos indisponível")}
	case len(paths) > 0:
		names := make([]string, len(paths))
		for i, p := range paths {
			names[i] = baseName(p)
		}
		return []Check{pass("ci", GroupCI, "CI", WeightCI, fmt.Sprintf("%s: %s", plural(len(paths), "workflow", "workflows"), strings.Join(names, ", ")))}
	default:
		return []Check{miss("ci", GroupCI, "CI", WeightCI, "nenhum workflow em .github/workflows/",
			"Adicione um workflow em .github/workflows (lint + testes + build)")}
	}
}

// ---- Testes (15): arquivos de teste na linguagem (10); workflow menciona teste (5) ----

// TestHeuristic descreve o padrão procurado para a linguagem (vai no relatório e no README).
func TestHeuristic(lang string) string {
	switch lang {
	case "Go":
		return "Go: *_test.go"
	case "JavaScript", "TypeScript":
		return "JS/TS: *.test.* / *.spec.* ou pasta test(s)/"
	case "Python":
		return "Python: test_*.py"
	default:
		return "genérica: test_*/_*test.*/*.test.*/*.spec.* ou pasta test(s)/"
	}
}

// CountTestFiles conta os arquivos de teste da árvore conforme a linguagem principal.
func CountTestFiles(lang string, t *Tree) int {
	if t == nil {
		return 0
	}
	n := 0
	for _, e := range t.Entries {
		if e.Type == "blob" && !isIgnored(e.Path) && isTestFile(lang, e.Path) {
			n++
		}
	}
	return n
}

func isTestFile(lang, path string) bool {
	base := baseName(path)
	// Artefatos gerados que casam o padrão sem ser teste: source map (*.test.js.map) e .d.ts.
	if strings.HasSuffix(base, ".map") || strings.HasSuffix(base, ".d.ts") {
		return false
	}
	switch lang {
	case "Go":
		return strings.HasSuffix(path, "_test.go")
	case "JavaScript", "TypeScript":
		return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || inTestDir(path)
	case "Python":
		return strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")
	}
	// Linguagens fora do MVP: heurística genérica, declarada no README.
	return inTestDir(path) ||
		strings.HasPrefix(base, "test_") || strings.Contains(base, "_test.") ||
		strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || strings.Contains(base, "_spec.")
}

// inTestDir diz se o arquivo está em alguma pasta test/ ou tests/ (em qualquer nível).
func inTestDir(path string) bool {
	i := strings.LastIndex(path, "/")
	if i < 0 {
		return false
	}
	return slices.Contains(strings.Split(path[:i], "/"), "test") ||
		slices.Contains(strings.Split(path[:i], "/"), "tests")
}

func isIgnored(path string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(s string) bool {
		return slices.Contains(ignoredDirs, s)
	})
}

// WorkflowMentionsTest diz se o texto de um workflow menciona teste.
func WorkflowMentionsTest(content string) bool {
	return testMentionRe.MatchString(content)
}

// workflowMentioningTest devolve o primeiro workflow cujo conteúdo menciona teste.
func workflowMentioningTest(wfs []Workflow) (Workflow, bool) {
	for _, w := range wfs {
		if WorkflowMentionsTest(w.Content) {
			return w, true
		}
	}
	return Workflow{}, false
}

func testChecks(ev Evidence) []Check {
	var files Check
	switch {
	case ev.TreeErr != nil:
		files = skip("test_files", GroupTests, "Arquivos de teste", 10, "árvore de arquivos indisponível")
	default:
		n := CountTestFiles(ev.Repo.Language, ev.Tree)
		if n > 0 {
			files = pass("test_files", GroupTests, "Arquivos de teste", 10,
				fmt.Sprintf("%s de teste (%s)", plural(n, "arquivo", "arquivos"), TestHeuristic(ev.Repo.Language)))
		} else {
			files = miss("test_files", GroupTests, "Arquivos de teste", 10,
				"nenhum arquivo de teste ("+TestHeuristic(ev.Repo.Language)+")",
				"Adicione testes no padrão da linguagem ("+TestHeuristic(ev.Repo.Language)+")")
		}
	}

	var ci Check
	if w, ok := workflowMentioningTest(ev.Workflows); ok {
		// Um workflow que menciona teste basta, mesmo que outro não tenha sido lido.
		name := baseName(w.Path)
		if name == "" {
			name = "workflow"
		}
		ci = pass("ci_tests", GroupTests, "CI roda testes", 5, name+" menciona testes")
	} else if ev.TreeErr != nil || ev.WorkflowErr != nil {
		ci = skip("ci_tests", GroupTests, "CI roda testes", 5, "workflows não lidos")
	} else {
		ci = miss("ci_tests", GroupTests, "CI roda testes", 5, "nenhum workflow menciona testes",
			"Rode os testes no CI (ex.: go test ./..., npm test, pytest)")
	}
	return []Check{files, ci}
}

// ---- Descrição + topics (10): descrição (5); >=3 topics (5) ----

func metaChecks(ev Evidence) []Check {
	var desc Check
	if d := strings.TrimSpace(ev.Repo.Description); d != "" {
		desc = pass("description", GroupMeta, "Descrição", 5, truncate(d, 60))
	} else {
		desc = miss("description", GroupMeta, "Descrição", 5, "descrição vazia",
			"Preencha a descrição do repositório (campo About)")
	}

	var topics Check
	if n := len(ev.Repo.Topics); n >= minTopics {
		topics = pass("topics", GroupMeta, "Topics", 5, plural(n, "topic", "topics"))
	} else {
		topics = miss("topics", GroupMeta, "Topics", 5, plural(n, "topic", "topics")+" (mínimo 3)",
			"Adicione pelo menos 3 topics (About → Manage topics)")
	}
	return []Check{desc, topics}
}

// ---- Commits (10): >=10 commits (5); última mensagem descritiva (5) ----

func commitChecks(ev Evidence) []Check {
	if ev.CommitsErr != nil {
		return []Check{
			skip("commit_count", GroupCommits, "Commits", 5, "histórico indisponível"),
			skip("commit_message", GroupCommits, "Última mensagem", 5, "histórico indisponível"),
		}
	}
	n := len(ev.Commits)
	var count Check
	if n >= minCommits {
		count = pass("commit_count", GroupCommits, "Commits", 5, "10+ commits")
	} else {
		count = miss("commit_count", GroupCommits, "Commits", 5, plural(n, "commit", "commits")+" (mínimo 10)",
			"Histórico curto: commits pequenos e frequentes contam mais")
	}

	var msg Check
	if n == 0 {
		msg = miss("commit_message", GroupCommits, "Última mensagem", 5, "sem commits",
			"Faça o primeiro commit com uma mensagem descritiva")
	} else {
		subject := ev.Commits[0].Subject()
		detail := fmt.Sprintf("última: %q", truncate(subject, 60))
		if IsDescriptiveCommit(subject) {
			msg = pass("commit_message", GroupCommits, "Última mensagem", 5, detail)
		} else {
			msg = miss("commit_message", GroupCommits, "Última mensagem", 5, detail,
				fmt.Sprintf("Use mensagens de commit descritivas (>= %d caracteres; evite \"update\" ou \"fix\" isolados)", minCommitMsgRunes))
		}
	}
	return []Check{count, msg}
}

// IsDescriptiveCommit: >=15 caracteres e não é "update"/"fix" isolado.
func IsDescriptiveCommit(message string) bool {
	s := strings.Trim(strings.ToLower(strings.TrimSpace(message)), ".!,;:")
	return utf8.RuneCountInString(s) >= minCommitMsgRunes && !vagueCommits[s]
}

// ---- Atividade (15): <30d=15, <90d=10, <365d=5, mais antigo=0 ----

// ActivityPoints pontua a distância até o último push.
func ActivityPoints(since time.Duration) int {
	switch {
	case since < 30*24*time.Hour:
		return 15
	case since < 90*24*time.Hour:
		return 10
	case since < 365*24*time.Hour:
		return 5
	}
	return 0
}

func activityChecks(ev Evidence) []Check {
	if ev.Repo.PushedAt == nil {
		return []Check{miss("activity", GroupActivity, "Atividade", WeightActivity, "sem pushes",
			"Faça push: o critério valoriza atividade nos últimos 30 dias")}
	}
	since := ev.Now.Sub(*ev.Repo.PushedAt)
	pts := ActivityPoints(since)
	detail := "último push hoje"
	if since >= 24*time.Hour {
		detail = "último push há " + plural(int(since.Hours()/24), "dia", "dias")
	}
	// É o único critério com crédito parcial (15/10/5/0), então não cabe em pass/miss.
	c := Check{ID: "activity", Group: GroupActivity, Label: "Atividade", Max: WeightActivity, Points: pts, Detail: detail, Audited: true}
	if pts < WeightActivity {
		c.Hint = "Faça push com frequência: o critério valoriza atividade nos últimos 30 dias"
	}
	return []Check{c}
}

// ---- Deploy/demo (15): homepage preenchida OU link de deploy no README ----

// IsDeployHost diz se o host é um dos domínios de deploy (ou subdomínio dele).
func IsDeployHost(host string) bool {
	h := strings.ToLower(host)
	for _, d := range deployDomains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

// DeployLink devolve o primeiro host de deploy linkado no texto ("" se não há).
func DeployLink(text string) (string, bool) {
	for _, l := range links(text) {
		u, err := url.Parse(l)
		if err != nil {
			continue
		}
		if h := u.Hostname(); IsDeployHost(h) {
			return h, true
		}
	}
	return "", false
}

func deployChecks(ev Evidence) []Check {
	if home := strings.TrimSpace(ev.Repo.Homepage); home != "" {
		return []Check{pass("deploy", GroupDeploy, "Deploy/demo", WeightDeploy, "homepage: "+home)}
	}
	switch {
	case ev.ReadmeErr != nil:
		return []Check{skip("deploy", GroupDeploy, "Deploy/demo", WeightDeploy, "README não lido e sem homepage")}
	case ev.Readme != nil:
		if host, ok := DeployLink(ev.Readme.Content); ok {
			return []Check{pass("deploy", GroupDeploy, "Deploy/demo", WeightDeploy, "link de deploy no README: "+host)}
		}
	}
	return []Check{miss("deploy", GroupDeploy, "Deploy/demo", WeightDeploy, "sem homepage e sem link de deploy no README",
		"Publique um demo e preencha o campo homepage ou link no README (vercel.app, netlify.app, railway.app, onrender.com, github.io)")}
}

// ---- avisos ----

// dependents lista, por recurso, os critérios que só podem ser avaliados com ele em mãos.
var dependents = map[string][]string{
	"árvore de arquivos":   {"license_file", "ci", "test_files", "ci_tests"},
	"README":               {"readme", "readme_link", "readme_sections", "deploy"},
	"histórico de commits": {"commit_count", "commit_message"},
	"workflows":            {"ci_tests"},
}

// dependsOnUnaudited diz se algum critério que depende desses recursos ficou não auditado.
func dependsOnUnaudited(whats []string, unaudited map[string]bool) bool {
	for _, what := range whats {
		for _, id := range dependents[what] {
			if unaudited[id] {
				return true
			}
		}
	}
	return false
}

// warnings descreve o que não pôde ser auditado — o relatório nunca inventa nota.
// Um mesmo erro derruba vários recursos de uma vez (um rate limit, por exemplo),
// então cada mensagem de erro distinta vira uma única linha, nomeando os recursos.
// A frase sobre critérios não auditados entra linha a linha, só quando um critério
// dependente daquele recurso de fato ficou assim: ler 5 workflows e todos rodarem
// teste não deixa nada de fora, e o aviso do teto não pode afirmar o contrário.
func warnings(ev Evidence, checks []Check) []string {
	all := []struct {
		what string
		err  error
	}{
		{"árvore de arquivos", ev.TreeErr},
		{"README", ev.ReadmeErr},
		{"histórico de commits", ev.CommitsErr},
		{"workflows", ev.WorkflowErr},
	}
	unaudited := map[string]bool{}
	for _, c := range checks {
		if !c.Audited {
			unaudited[c.ID] = true
		}
	}
	type group struct {
		whats []string
		msg   string
	}
	var groups []*group
	byMsg := map[string]*group{}
	for _, it := range all {
		if it.err == nil {
			continue
		}
		// errors.Join separa erros com \n; num aviso de uma linha, vira "; ".
		msg := strings.ReplaceAll(it.err.Error(), "\n", "; ")
		g, ok := byMsg[msg]
		if !ok {
			g = &group{msg: msg}
			byMsg[msg] = g
			groups = append(groups, g)
		}
		g.whats = append(g.whats, it.what)
	}

	w := []string{}
	for _, g := range groups {
		line := "não foi possível obter " + strings.Join(g.whats, ", ") + " (" + g.msg + ")"
		if dependsOnUnaudited(g.whats, unaudited) {
			line += " — os critérios dependentes não foram auditados e pontuam 0"
		}
		w = append(w, line)
	}
	if ev.Tree != nil && ev.Tree.Truncated {
		w = append(w, "árvore de arquivos truncada (repositório muito grande): a busca por arquivos pode estar incompleta")
	}
	return w
}

// truncate encurta um texto para no máximo max runes, com reticências.
func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

// plural formata "1 arquivo" / "3 arquivos".
func plural(n int, singular, pluralForm string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, pluralForm)
}
