// Package telemetry builds a program's OpenTelemetry providers (traces, metrics and logs) once, in the
// composition root, and hands them to the code that instruments itself. It is off by default: with
// Config.Enabled false, the providers are OpenTelemetry's no-ops, so code never checks whether
// telemetry is on, and turning it on is a setting, never a code change.
//
// No OpenTelemetry global is ever set or read: a program passes the providers where they are needed.
// The package reads no environment variable either; config fills Config from the environment and
// the stage's file.
//
// # Off by default
//
// Config.Enabled is false until the OTEL_ENABLED setting (read by config) turns it on, and then the
// providers export over OTLP/HTTP, spans by Config.SampleRatio. The settings are validated even
// when off. The SDK still reads the OTEL_* variables that tune it (OTEL_BSP_*, OTEL_BLRP_*,
// OTEL_METRIC_EXPORT_INTERVAL, OTEL_EXPORTER_OTLP_CERTIFICATE, OTEL_RESOURCE_ATTRIBUTES, which
// adds attributes and never replaces the service's own); the endpoint, headers, compression,
// sampler and service name come only from Config and Service.
//
// # Export failures
//
// A collector that is down never blocks the program: a failed export is logged once per signal
// when an outage starts (telemetry.export.failed) and once when it ends
// (telemetry.export.recovered), and its batch is lost. ForceFlush and Shutdown wait at most for
// their context.
//
// # Usage
//
// Build the Telemetry once, in the composition root, and pass its providers where they are
// needed. Call Shutdown last, on a fresh context with its own timeout, not on one that is already
// done: the final batches need the time to leave.
//
//	tel, err := telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, slog.New(slog.DiscardHandler))
//	if err != nil {
//		panic(err)
//	}
//	defer func() {
//		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
//		defer cancel()
//		if err := tel.Shutdown(ctx); err != nil {
//			slog.Warn("telemetry.shutdownFailed", "error", err)
//		}
//	}()
//
//	tracer := telemetry.NewTracer(tel.TracerProvider(), "orders")
//	ctx, span := tracer.Start(context.Background(), "orders.createOrder", "orderID", 42)
//	defer span.End()
//
//	// Err records the failure on the span when it is the system's and returns it unchanged.
//	fmt.Println(span.Err(findOrder(ctx, 42)))
//
// Runnable examples: tests/units/telemetry/example_test.go.
package telemetry
