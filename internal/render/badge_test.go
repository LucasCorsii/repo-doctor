package render

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestBadgeHasScoreAndColor(t *testing.T) {
	tests := []struct {
		score int
		color string
	}{
		{100, "#4c1"}, {80, "#4c1"}, {79, "#dfb317"}, {50, "#dfb317"}, {49, "#e05d44"}, {0, "#e05d44"},
	}
	for _, tt := range tests {
		svg, err := Badge("repo-doctor", tt.score)
		if err != nil {
			t.Fatal(err)
		}
		msg := fmt.Sprintf("%d/100", tt.score)
		if !strings.Contains(svg, `fill="`+tt.color+`"`) {
			t.Errorf("score %d: cor %s ausente em %s", tt.score, tt.color, svg)
		}
		if !strings.Contains(svg, ">"+msg+"<") || !strings.Contains(svg, ">repo-doctor<") {
			t.Errorf("score %d: textos %q/repo-doctor ausentes em %s", tt.score, msg, svg)
		}
	}
}

func TestBadgeIsWellFormedXML(t *testing.T) {
	svg, err := Badge("repo-doctor", 72)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(svg, "<svg") || !strings.HasSuffix(svg, "</svg>\n") {
		t.Errorf("deveria ser um SVG puro, começa com %q", svg[:min(len(svg), 20)])
	}
	dec := xml.NewDecoder(strings.NewReader(svg))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("SVG mal formado: %v\n%s", err, svg)
		}
	}
}

var widthRe = regexp.MustCompile(`width="(\d+)"`)

func TestBadgeWidthFitsLabelAndClampsScore(t *testing.T) {
	narrow, _ := Badge("a", 10)
	wide, _ := Badge("um rótulo bem comprido", 10)
	wn, _ := strconv.Atoi(widthRe.FindStringSubmatch(narrow)[1])
	ww, _ := strconv.Atoi(widthRe.FindStringSubmatch(wide)[1])
	if ww <= wn {
		t.Errorf("rótulo maior deveria gerar badge mais largo: %d vs %d", ww, wn)
	}

	for score, want := range map[int]string{-5: "0/100", 150: "100/100"} {
		svg, _ := Badge("repo-doctor", score)
		if !strings.Contains(svg, ">"+want+"<") {
			t.Errorf("score %d deveria ser limitado a %q", score, want)
		}
	}
}

func TestBadgeEscapesLabel(t *testing.T) {
	svg, err := Badge(`<b>&"x`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(svg, "<b>") || !strings.Contains(svg, "&lt;b&gt;&amp;&#34;x") {
		t.Errorf("rótulo deveria ser escapado: %s", svg)
	}
}
