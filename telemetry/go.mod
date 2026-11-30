module go.g3deon.com/pkgs/telemetry

go 1.26.0

require (
	go.g3deon.com/pkgs/fault v0.0.0
	go.opentelemetry.io/otel v1.47.0
	go.opentelemetry.io/otel/log v1.47.0
	go.opentelemetry.io/otel/metric v1.47.0
	go.opentelemetry.io/otel/trace v1.47.0
)

require github.com/cespare/xxhash/v2 v2.3.0 // indirect

replace go.g3deon.com/pkgs/fault => ../fault
