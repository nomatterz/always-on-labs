// Package tracing sends traces of what the agent does to an OpenTelemetry
// endpoint such as Phoenix.
package tracing

import (
	"context"
	"os"
	"slices"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.temporal.io/googleadk"
)

// Setup starts sending traces if OTEL_EXPORTER_OTLP_ENDPOINT is set. The
// standard OTEL_* env vars configure it. Call stop at the end to send the rest.
func Setup(ctx context.Context, failed func(error)) (stop func(context.Context) error, err error) {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	// A workflow that goes on after a restart repeats its steps so far, but not in the traces.
	provider := googleadk.NewReplaySafeTracerProvider(trace.WithBatcher(phoenixExporter{exporter}))
	otel.SetTracerProvider(provider)
	otel.SetErrorHandler(otel.ErrorHandlerFunc(failed))
	return provider.Shutdown, nil
}

// phoenixExporter fills in what Phoenix needs to show the steps recorded by ADK.
type phoenixExporter struct{ trace.SpanExporter }

func (e phoenixExporter) ExportSpans(ctx context.Context, spans []trace.ReadOnlySpan) error {
	converted := make([]trace.ReadOnlySpan, len(spans))
	for i, s := range spans {
		converted[i] = phoenixSpan{s}
	}
	return e.SpanExporter.ExportSpans(ctx, converted)
}

type phoenixSpan struct{ trace.ReadOnlySpan }

// Status is OK for every step that did not fail, which OpenTelemetry leaves unset.
func (s phoenixSpan) Status() trace.Status {
	if status := s.ReadOnlySpan.Status(); status.Code != codes.Unset {
		return status
	}
	return trace.Status{Code: codes.Ok}
}

func (s phoenixSpan) Attributes() []attribute.KeyValue {
	all := slices.Clone(s.ReadOnlySpan.Attributes())
	for i, a := range all {
		// Phoenix only shows messages as a conversation if they are JSON text.
		if t := a.Value.Type(); t == attribute.SLICE || t == attribute.MAP {
			all[i].Value = attribute.StringValue(a.Value.String())
		}
		switch a.Key {
		case "gen_ai.output.messages":
			all = append(all, attribute.KeyValue{Key: "output.value", Value: all[i].Value})
		case "gen_ai.tool.call.arguments":
			all = append(all, attribute.KeyValue{Key: "input.value", Value: all[i].Value})
		case "gen_ai.operation.name":
			if a.Value.AsString() == "invoke_workflow" { // the only one that Phoenix does not know
				all = append(all, attribute.String("openinference.span.kind", Chain))
			}
		}
	}
	return all
}

// Kinds of steps, as Phoenix names them.
const (
	Agent = "AGENT"
	Chain = "CHAIN"
	LLM   = "LLM"
)

// Start begins a step of the agent, below the one in ctx. Phoenix shows steps with
// the same session together, if it is not empty. Call end with the result.
func Start(ctx context.Context, kind, task, session, input string) (_ context.Context, end func(output string, err error, more ...attribute.KeyValue)) {
	name := session[strings.LastIndex(session, "/")+1:] // Phoenix cuts long names off, and has the whole one as the session
	ctx, span := otel.Tracer("triage-agent").Start(ctx, strings.TrimSpace(task+" "+name))
	if session != "" {
		span.SetAttributes(attribute.String("session.id", session))
	}
	span.SetAttributes(attribute.String("openinference.span.kind", kind), attribute.String("input.value", input))
	return ctx, func(output string, err error, more ...attribute.KeyValue) {
		span.SetAttributes(attribute.String("output.value", output))
		span.SetAttributes(more...)
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}
}
