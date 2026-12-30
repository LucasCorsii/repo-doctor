package audit

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// Se alguém mexer num peso, este teste falha: a soma tem que continuar 100.
func TestWeightsSumTo100(t *testing.T) {
	sum := WeightReadme + WeightLicense + WeightCI + WeightTests + WeightMeta + WeightCommits + WeightActivity + WeightDeploy
	if sum != 100 {
		t.Fatalf("soma dos pesos = %d, deveria ser 100", sum)
	}
}

// O total máximo é 100 em qualquer estado — inclusive quando um critério vira
// "não auditado" ou quando o README ausente colapsa três subcritérios em um.
func TestTotalMaxIsAlways100(t *testing.T) {
	perfect := perfectEvidence()
	rateLimited := perfectEvidence()
	rateLimited.TreeErr, rateLimited.ReadmeErr, rateLimited.CommitsErr, rateLimited.WorkflowErr =
		errors.New("rate limit"), errors.New("rate limit"), errors.New("rate limit"), errors.New("rate limit")

	tests := []struct {
		name string
		ev   Evidence
	}{
		{"repositório perfeito", perfect},
		{"repositório vazio (só o repo)", Evidence{Now: now, Repo: Repo{FullName: "x/empty"}}},
		{"tudo indisponível por rate limit", rateLimited},
		{"sem README", func() Evidence { e := perfectEvidence(); e.Readme = nil; return e }()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Run(tt.ev)
			max := 0
			for _, c := range res.Checks {
				max += c.Max
				if c.Points < 0 || c.Points > c.Max {
					t.Errorf("%s: pontos %d fora de [0, %d]", c.ID, c.Points, c.Max)
				}
			}
			if max != 100 {
				t.Errorf("soma dos máximos = %d, deveria ser 100 (checks: %+v)", max, res.Checks)
			}
			if res.Score != Total(res.Checks) || res.Score < 0 || res.Score > 100 {
				t.Errorf("score %d inconsistente", res.Score)
			}
		})
	}
}

func TestColor(t *testing.T) {
	tests := []struct {
		score int
		want  string
	}{
		{100, ColorGreen}, {80, ColorGreen}, {79, ColorYellow}, {50, ColorYellow}, {49, ColorRed}, {0, ColorRed},
	}
	for _, tt := range tests {
		if got := Color(tt.score); got != tt.want {
			t.Errorf("Color(%d) = %q, queria %q", tt.score, got, tt.want)
		}
	}
}

func TestRunPerfectScores100(t *testing.T) {
	res := Run(perfectEvidence())
	if res.Score != 100 || res.Color != ColorGreen {
		t.Errorf("score/cor = %d/%s, queria 100/green", res.Score, res.Color)
	}
	if len(res.Gains) != 0 || len(res.Warnings) != 0 {
		t.Errorf("repositório perfeito sem ganhos nem avisos: %+v %+v", res.Gains, res.Warnings)
	}
	if res.Repo != "lucas/proj" || !res.CheckedAt.Equal(now) {
		t.Errorf("repo/checkedAt = %q/%v", res.Repo, res.CheckedAt)
	}
}

// O README promete `[]` (não `null`) para listas vazias no JSON de CI.
func TestRunJSONEmptyListsAreArrays(t *testing.T) {
	data, err := json.Marshal(Run(perfectEvidence()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"gains":[]`, `"warnings":[]`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON sem %s: %s", want, data)
		}
	}
}

func TestGainsSortedByImpactAndSkipUnaudited(t *testing.T) {
	ev := perfectEvidence()
	ev.Repo.Topics = nil                  // -5
	ev.Repo.Homepage = ""                 // -15 (o README linka vercel, então precisa tirar o link também)
	ev.Readme.Content = "só texto"        // link -5, seções -5
	ev.TreeErr = errors.New("rate limit") // licença/CI/testes não auditados
	ev.Workflows = nil                    // nada foi lido, como no cliente real
	// agora a árvore está "indisponível" mas o README continua: deploy fica 0 auditado

	res := Run(ev)
	points := make([]int, len(res.Gains))
	for i, g := range res.Gains {
		points[i] = g.Points
		if g.Hint == "" {
			t.Errorf("ganho %q sem dica", g.Label)
		}
	}
	if !slices.IsSortedFunc(points, func(a, b int) int { return b - a }) {
		t.Errorf("gains não ordenados por impacto: %v", points)
	}
	if len(points) == 0 || points[0] != 15 {
		t.Errorf("maior ganho deveria valer 15 (deploy), veio %v", points)
	}
	for _, c := range res.Checks {
		if !c.Audited && slices.ContainsFunc(res.Gains, func(g Gain) bool { return g.Label == c.Label }) {
			t.Errorf("critério não auditado %q não deveria aparecer nos ganhos", c.Label)
		}
	}
}

func TestRunEmptyRepoIsHonest(t *testing.T) {
	res := Run(Evidence{Now: now, Repo: Repo{FullName: "x/empty"}})
	if res.Score != 0 || res.Color != ColorRed {
		t.Errorf("repo vazio deveria ter 0/red, veio %d/%s", res.Score, res.Color)
	}
	for _, c := range res.Checks {
		if !c.Audited {
			t.Errorf("repo vazio: tudo é auditável (e está faltando), %q veio não auditado", c.ID)
		}
	}
	if len(res.Warnings) != 0 {
		t.Errorf("repo vazio não gera avisos: %q", res.Warnings)
	}
	if len(res.Gains) == 0 {
		t.Error("repo vazio deveria listar ganhos")
	}
}

func TestRunRateLimitNeverInventsScore(t *testing.T) {
	ev := perfectEvidence()
	ev.TreeErr = errors.New("limite de requisições")
	ev.ReadmeErr = errors.New("limite de requisições")
	ev.CommitsErr = errors.New("limite de requisições")
	ev.WorkflowErr = errors.New("limite de requisições")
	ev.Workflows = nil // nada foi lido, como no cliente real
	ev.Readme = nil

	res := Run(ev)
	// Só o que vem do próprio repo é auditado: descrição 5 + topics 5 + tipo de licença 5 + atividade 15 = 30.
	// Deploy cai no README (indisponível) → não auditado. README inteiro → não auditado.
	if res.Score != 30 {
		t.Errorf("score = %d, queria 30 (só o que dá para auditar)", res.Score)
	}
	unaudited := 0
	for _, c := range res.Checks {
		if !c.Audited {
			unaudited++
			if c.Points != 0 {
				t.Errorf("%s não auditado com %d pontos", c.ID, c.Points)
			}
		}
	}
	if unaudited == 0 {
		t.Error("esperava critérios não auditados")
	}
	if len(res.Warnings) == 0 {
		t.Error("esperava avisos explicando o que não foi auditado")
	}
	for _, w := range res.Warnings {
		if !strings.Contains(w, "limite de requisições") {
			t.Errorf("aviso deveria citar o motivo: %q", w)
		}
	}
}
