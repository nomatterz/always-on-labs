package decision

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOngoingFaultIsFlagged(t *testing.T) {
	expectAttention(t, true, gemini(t, 0.9, 0.9, 0.1))
}

func TestStoppedFaultIsNotFlagged(t *testing.T) {
	expectAttention(t, false, gemini(t, 0.1, 0.9, 0.1))
}

func TestHarmlessRepeatIsNotFlagged(t *testing.T) {
	expectAttention(t, false, gemini(t, 0.9, 0.1, 0.1))
}

func TestPastHarmIsFlagged(t *testing.T) {
	expectAttention(t, true, gemini(t, 0.1, 0.1, 0.9))
}

func TestCriticalNeedsMoreCertainty(t *testing.T) {
	a, err := geminiCritical(t, 0.56).Decide(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if a.Critical {
		t.Error("got critical for a probability of 0.56")
	}
}

func TestOpenAIGivesSameVerdict(t *testing.T) {
	got, err := openAI(t, predicate("harm", 0.1), predicate("critical", 0.56), predicate("broken", 0.9), predicate("ongoing", 0.9)).Decide(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Answers{Ongoing: true, Broken: true}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAnswersAreNotMixedUp(t *testing.T) {
	v, err := gemini(t, 0.1, 0.9, 0.1).Decide(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Ongoing || !v.Broken || v.Harm {
		t.Errorf("got %+v, want only Broken", v)
	}
}

func TestRejectsMissingAnswer(t *testing.T) {
	expectError(t, openAI(t, predicate("ongoing", 0.9)))
}

func TestRejectsRefusal(t *testing.T) {
	expectError(t, openAI(t, predicate("ongoing", 0.9), predicate("broken", 0.9), predicate("harm", 0.1), `{"type":"refusal","name":"critical"}`))
}

// gemini returns a model whose API always gives these probabilities.
func gemini(t *testing.T, ongoing, broken, harm float64) Model {
	t.Helper()
	return geminiAnswers(t, ongoing, broken, harm, 0.1)
}

func geminiCritical(t *testing.T, critical float64) Model {
	t.Helper()
	return geminiAnswers(t, 0.9, 0.9, 0.1, critical)
}

func geminiAnswers(t *testing.T, ongoing, broken, harm, critical float64) Model {
	t.Helper()
	t.Setenv("GOOGLE_GEMINI_BASE_URL", serve(t, fmt.Sprintf(`{"answers":{
		"ongoing":{"type":"noul","noul":%g,"confidence":0.9},
		"broken":{"type":"noul","noul":%g,"confidence":0.9},
		"harm":{"type":"noul","noul":%g,"confidence":0.9},
		"critical":{"type":"noul","noul":%g,"confidence":0.9}}}`, ongoing, broken, harm, critical)))
	g, err := NewGemini(t.Context(), "key", "model", nil)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// openAI returns a model whose API always gives these answers.
func openAI(t *testing.T, answers ...string) Model {
	t.Helper()
	return NewOpenAI(serve(t, `{"answers":[`+strings.Join(answers, ",")+`]}`), "key", "model", nil)
}

func predicate(name string, probability float64) string {
	return fmt.Sprintf(`{"type":"predicate","name":%q,"probability":%g}`, name, probability)
}

func serve(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func expectAttention(t *testing.T, want bool, m Model) {
	t.Helper()
	v, err := m.Decide(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Attention() != want {
		t.Errorf("got attention %t, want %t", v.Attention(), want)
	}
}

func expectError(t *testing.T, m Model) {
	t.Helper()
	if v, err := m.Decide(t.Context(), ""); err == nil {
		t.Errorf("got %+v, want an error", v)
	}
}
