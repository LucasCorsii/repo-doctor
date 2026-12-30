package qa

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LucasCorsii/repo-doctor/internal/audit"
)

// Promessa (README): "só os 5 primeiros workflows são lidos, com aviso quando o teto é atingido" e
// "Avisos … os critérios dependentes não foram auditados e pontuam 0". O aviso do teto não pode
// afirmar que algo ficou não auditado quando "CI roda testes" foi auditado com nota cheia.
func TestCapWarningIsTrueWhenCItestsPassed(t *testing.T) {
	c, f := newFake(t, "")
	routeWorkflows(f, 7, qaWorkflow) // 7 workflows, todos rodam test
	res := audit.Run(collect(t, c))

	ci := checkByID(t, res.Checks, "ci_tests")
	if ci.Points != 5 || !ci.Audited {
		t.Fatalf("pré-condição: ci_tests deveria vir 5/5 auditado, veio %+v", ci)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("pré-condição: o teto de 5 workflows deveria gerar aviso")
	}
	var unaudited []string
	for _, ch := range res.Checks {
		if !ch.Audited {
			unaudited = append(unaudited, ch.ID)
		}
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "não foram auditados e pontuam 0") {
			t.Errorf("aviso falso: %q — nenhum critério ficou não auditado (não auditados: %q; ci_tests = %+v)", w, unaudited, ci)
		}
	}
}

// Promessa (README): "com aviso quando o teto é atingido" — o aviso do teto não pode sumir quando um
// dos workflows lidos falha por outro motivo (o erro do workflow sobrescreve o do teto).
func TestCapWarningSurvivesAFailedWorkflow(t *testing.T) {
	c, f := newFake(t, "")
	routeWorkflows(f, 7, qaWorkflow)
	f.routes["/repos/o/r/contents/.github/workflows/wf-2.yml"] = ghReply{status: http.StatusInternalServerError, body: `{}`}
	res := audit.Run(collect(t, c))
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "teto") {
		t.Errorf("7 workflows e wf-2 em 500: nenhum aviso menciona o teto — 2 workflows não lidos sem aviso: %q", res.Warnings)
	}
}
