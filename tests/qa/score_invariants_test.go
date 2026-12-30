package qa

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// Promessa: score 0–100 com soma dos pesos sempre 100; não auditado pontua 0 e nunca vira ganho;
// "maiores ganhos" ordenada por impacto. O ataque percorre as 81 combinações de disponibilidade
// (presente / vazio / ilegível) dos quatro recursos opcionais e exige coerência em cada uma.
func TestScoreCoherenceAcrossEveryEvidenceState(t *testing.T) {
	type variant struct {
		name  string
		apply func(*audit.Evidence)
	}
	noop := func(*audit.Evidence) {}
	noTest := func(e *audit.Evidence) {
		e.Workflows = []audit.Workflow{{Path: ".github/workflows/build.yml", Content: "run: build"}}
	}
	readme := []variant{
		{"presente", noop},
		{"ausente", func(e *audit.Evidence) { e.Readme = nil }},
		{"ilegível", func(e *audit.Evidence) { e.Readme, e.ReadmeErr = nil, errBoom }},
	}
	tree := []variant{
		{"presente", noop},
		{"vazia", func(e *audit.Evidence) { e.Tree = &audit.Tree{} }},
		{"ilegível", func(e *audit.Evidence) { e.Tree, e.TreeErr = nil, errBoom }},
	}
	history := []variant{
		{"presente", noop},
		{"vazio", func(e *audit.Evidence) { e.Commits = nil }},
		{"ilegível", func(e *audit.Evidence) { e.Commits, e.CommitsErr = nil, errBoom }},
	}
	workflows := []variant{
		{"lidos", noop},
		{"sem menção", noTest},
		{"ilegíveis", func(e *audit.Evidence) { e.Workflows, e.WorkflowErr = nil, errBoom }},
	}
	for _, r := range readme {
		for _, tr := range tree {
			for _, h := range history {
				for _, w := range workflows {
					state := "readme " + r.name + " / árvore " + tr.name + " / commits " + h.name + " / workflows " + w.name
					ev := perfectEvidence()
					r.apply(&ev)
					tr.apply(&ev)
					h.apply(&ev)
					w.apply(&ev)
					var res audit.Result
					noPanic(t, "Run ("+state+")", func() { res = audit.Run(ev) })
					assertCoherent(t, state, ev, res)
				}
			}
		}
	}
}

func assertCoherent(t *testing.T, state string, ev audit.Evidence, res audit.Result) {
	t.Helper()
	seen := map[string]bool{}
	maxSum, unaudited, lost := 0, 0, 0
	for _, c := range res.Checks {
		if seen[c.ID] {
			t.Errorf("%s: critério duplicado %q", state, c.ID)
		}
		seen[c.ID] = true
		if c.Max <= 0 {
			t.Errorf("%s: %s sem peso (Max=%d)", state, c.ID, c.Max)
		}
		maxSum += c.Max
		if c.Points < 0 || c.Points > c.Max {
			t.Errorf("%s: %s com %d pontos fora de [0, %d]", state, c.ID, c.Points, c.Max)
		}
		switch {
		case !c.Audited:
			unaudited++
			if c.Points != 0 || c.Hint != "" {
				t.Errorf("%s: %s não auditado com %d pontos e dica %q — nunca recebe nota nem vira ganho", state, c.ID, c.Points, c.Hint)
			}
		case c.Points < c.Max:
			lost++
			if c.Hint == "" {
				t.Errorf("%s: %s auditado perdeu %d pontos sem ação para o usuário", state, c.ID, c.Max-c.Points)
			}
		}
	}
	if maxSum != 100 {
		t.Errorf("%s: soma dos pesos = %d, queria 100", state, maxSum)
	}
	if res.Score != audit.Total(res.Checks) || res.Score < 0 || res.Score > 100 {
		t.Errorf("%s: score %d inconsistente com os critérios (%d)", state, res.Score, audit.Total(res.Checks))
	}
	if res.Color != audit.Color(res.Score) {
		t.Errorf("%s: cor %s não corresponde ao score %d", state, res.Color, res.Score)
	}
	if res.Repo != ev.Repo.FullName || !res.CheckedAt.Equal(ev.Now) {
		t.Errorf("%s: repo/checked_at = %q/%v, queria %q/%v", state, res.Repo, res.CheckedAt, ev.Repo.FullName, ev.Now)
	}
	if len(res.Gains) != lost {
		t.Errorf("%s: %d ganhos para %d critérios auditados que perderam pontos", state, len(res.Gains), lost)
	}
	points := make([]int, len(res.Gains))
	for i, g := range res.Gains {
		points[i] = g.Points
		if g.Points <= 0 || g.Label == "" || g.Hint == "" {
			t.Errorf("%s: ganho mal formado %+v", state, g)
		}
	}
	if !slices.IsSortedFunc(points, func(a, b int) int { return b - a }) {
		t.Errorf("%s: ganhos fora de ordem de impacto: %v", state, points)
	}
	if unaudited > 0 && len(res.Warnings) == 0 {
		t.Errorf("%s: %d critérios não auditados e nenhum aviso", state, unaudited)
	}
}

// Promessa (types.go): "a mesma evidência produz sempre o mesmo resultado" — e o JSON de CI é
// estável em ida e volta.
func TestRunIsDeterministicAndJSONRoundTrips(t *testing.T) {
	ev := perfectEvidence()
	first, err := json.Marshal(audit.Run(ev))
	if err != nil {
		t.Fatal(err)
	}
	second, err := json.Marshal(audit.Run(ev))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Error("a mesma evidência produziu dois JSON diferentes")
	}
	var back audit.Result
	if err := json.Unmarshal(first, &back); err != nil {
		t.Fatalf("JSON do resultado não volta: %v", err)
	}
	again, err := json.Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(first) {
		t.Errorf("JSON muda depois de ida e volta:\n%s\n%s", first, again)
	}
}
