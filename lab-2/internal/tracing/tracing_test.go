package tracing

import (
	"errors"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestStepShowsItsResult(t *testing.T) {
	if got := step(t, "cause", nil); !contains(got.Attributes, attribute.String("output.value", "cause")) {
		t.Errorf("got attributes %v", got.Attributes)
	}
}

func TestFailedStepIsMarked(t *testing.T) {
	if got := step(t, "", errors.New("model is down")).Status; got.Code != codes.Error || got.Description != "model is down" {
		t.Errorf("got status %+v", got)
	}
}

func TestSuccessfulStepIsOK(t *testing.T) {
	if got := step(t, "cause", nil).Status.Code; got != codes.Ok {
		t.Errorf("got status %v", got)
	}
}

func TestMessagesAreSentAsJSON(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	provider := trace.NewTracerProvider(trace.WithSyncer(phoenixExporter{spans}))
	_, span := provider.Tracer("").Start(t.Context(), "model call")
	message := attribute.MapValue(attribute.String("role", "user"))
	span.SetAttributes(attribute.KeyValue{Key: "messages", Value: attribute.SliceValue(message)})
	span.End()
	if got := spans.GetSpans()[0].Attributes; !contains(got, attribute.String("messages", `[{"role":"user"}]`)) {
		t.Errorf("got attributes %v", got)
	}
}

func step(t *testing.T, output string, err error) tracetest.SpanStub {
	t.Helper()
	spans := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(trace.NewTracerProvider(trace.WithSyncer(phoenixExporter{spans})))
	_, end := Start(t.Context(), Agent, "investigate", "pod", "input")
	end(output, err)
	return spans.GetSpans()[0]
}

func contains(all []attribute.KeyValue, want attribute.KeyValue) bool {
	for _, a := range all {
		if a == want {
			return true
		}
	}
	return false
}
