package decision

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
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

func TestChatModelGivesSameVerdict(t *testing.T) {
	expectAttention(t, true, chat(t, `{"ongoing":true,"broken":true,"harm":false,"critical":false}`))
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
	expectError(t, chat(t, `{"ongoing":true}`))
}

func TestRejectsAnswerThatIsNotJSON(t *testing.T) {
	expectError(t, chat(t, `It looks bad.`))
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

// chat returns a model that always replies with content.
func chat(t *testing.T, content string) Model {
	t.Helper()
	url := serve(t, `{"choices":[{"message":{"role":"assistant","content":`+strconv.Quote(content)+`}}]}`)
	return NewChat(openai.NewClient(option.WithBaseURL(url), option.WithAPIKey("key")), "model", nil)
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
