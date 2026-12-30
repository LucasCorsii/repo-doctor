package qa

import (
	"testing"
	"time"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// Promessa (SKILL): "última mensagem descritiva — ≥15 caracteres e não é update/fix isolados".
// O primeiro caso é a regra literal: "Initial commit" tem 14 e perde 5 pontos (observação ao Arquiteto).
func TestIsDescriptiveCommitAdversarial(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"Initial commit", false},
		{"update update update", true},
		{"..update..", false},
		{"FIX!", false},
		{" WIP ", false},
		{"  Corrige o parser  ", true},
		{"fix: corrige o parser", true},
		{"🚀🚀🚀", false},
		{"...", false},
	}
	for _, tc := range cases {
		if got := audit.IsDescriptiveCommit(tc.in); got != tc.want {
			t.Errorf("IsDescriptiveCommit(%q) = %v, queria %v", tc.in, got, tc.want)
		}
	}
}

// Promessa: é o ASSUNTO da última mensagem que conta — o corpo não entra na conta.
func TestCommitMessageUsesSubjectOnly(t *testing.T) {
	ev := perfectEvidence()
	ev.Commits[0].Commit.Message = "update\n\nCorrige a validação do token de acesso"
	if c := checkByID(t, audit.Run(ev).Checks, "commit_message"); c.Points != 0 {
		t.Errorf("corpo longo não deveria disfarçar o assunto 'update': %+v", c)
	}
	ev.Commits[0].Commit.Message = "Corrige a validação do token\n\nupdate"
	if c := checkByID(t, audit.Run(ev).Checks, "commit_message"); c.Points != 5 {
		t.Errorf("assunto descritivo com corpo vago deveria passar: %+v", c)
	}
}

// Promessa (SKILL): atividade pela distância do último push — relógio zerado, datas extremas e push
// no futuro não podem derrubar nem produzir nota fora de {0, 5, 10, 15}.
func TestActivityExtremeTimesDoNotPanic(t *testing.T) {
	zero := time.Time{}
	far := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		now, pushed time.Time
	}{
		{"Now zero", zero, qaNow},
		{"push na data zero", qaNow, zero},
		{"push no ano 9999", qaNow, far},
		{"push 48h no futuro", qaNow, qaNow.Add(48 * time.Hour)},
	}
	for _, tc := range cases {
		ev := perfectEvidence()
		ev.Now, ev.Repo.PushedAt = tc.now, &tc.pushed
		var res audit.Result
		noPanic(t, "Run ("+tc.name+")", func() { res = audit.Run(ev) })
		c := checkByID(t, res.Checks, "activity")
		switch c.Points {
		case 0, 5, 10, 15:
		default:
			t.Errorf("%s: pontos de atividade fora da tabela: %d", tc.name, c.Points)
		}
		if c.Detail == "" || res.Score < 0 || res.Score > 100 {
			t.Errorf("%s: atividade %+v, score %d", tc.name, c, res.Score)
		}
	}
}
