package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// initOTelProvider mengkonfigurasi OpenTelemetry untuk Dynatrace.
//
// Secara default OTLP network export DIMATIKAN. OneAgent OpenTelemetry span
// sensor menangkap span langsung in-process (via injeksi ke Go binary dinamis),
// meng-enrich, dan meneruskan ke Dynatrace sebagai bagian dari PurePath service
// ":8080". Jadi export jaringan tidak diperlukan — malah bikin service UNIFIED
// "sample-order-service" duplikat lewat trace ingest.
//
// Set DT_OTLP_EXPORT=true kalau ingin app mengirim OTLP langsung (mode tanpa
// OneAgent, atau demo trace ingest).
func initOTelProvider(ctx context.Context) (func(context.Context) error, error) {
	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(getEnv("SERVICE_NAME", "sample-order-service")),
			semconv.ServiceVersion("1.0.0"),
			attribute.String("deployment.environment.name", getEnv("APP_ENV", "development")),
		),
		resource.WithHost(),
		resource.WithProcess(),
		resource.WithOS(),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create OTel resource: %w", err)
	}

	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	}

	if getEnv("DT_OTLP_EXPORT", "false") == "true" {
		exporter, err := newOTLPExporter(ctx)
		if err != nil {
			return nil, err
		}
		opts = append(opts, sdktrace.WithBatcher(exporter,
			sdktrace.WithBatchTimeout(2*time.Second),
			sdktrace.WithMaxExportBatchSize(512),
		))
		slog.Info("OTLP network export ENABLED")
	} else {
		slog.Info("OTLP network export disabled; relying on OneAgent OTel span sensor (in-process capture)")
	}

	tp := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(tp)

	// W3C TraceContext + Baggage — kompatibel dengan Dynatrace distributed tracing
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	return tp.Shutdown, nil
}

// newOTLPExporter membuat OTLP HTTP exporter ke Dynatrace.
//
// Dua mode:
//  1. Via OneAgent local collector: DT_OTLP_ENDPOINT=http://localhost:14499 (WithInsecure)
//  2. Direct ke Dynatrace Managed API: DT_OTLP_ENDPOINT=https://domain/e/ENV_ID + DT_API_TOKEN
func newOTLPExporter(ctx context.Context) (sdktrace.SpanExporter, error) {
	rawEndpoint := getEnv("DT_OTLP_ENDPOINT", "http://localhost:14499")
	apiToken := os.Getenv("DT_API_TOKEN")

	parsedURL, err := url.Parse(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid DT_OTLP_ENDPOINT %q: %w", rawEndpoint, err)
	}
	host := parsedURL.Host
	isHTTPS := parsedURL.Scheme == "https"

	opts := []otlptracehttp.Option{
		otlptracehttp.WithEndpoint(host),
		otlptracehttp.WithURLPath("/otlp/v1/traces"),
		otlptracehttp.WithTimeout(10 * time.Second),
	}

	if apiToken != "" {
		opts = append(opts, otlptracehttp.WithHeaders(map[string]string{
			"Authorization": "Api-Token " + apiToken,
		}))
		slog.Info("OTel exporter: direct to Dynatrace Managed", "host", host)
	} else {
		if !isHTTPS {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		slog.Info("OTel exporter: via OneAgent local collector", "host", host)
	}

	exporter, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create OTLP exporter: %w", err)
	}
	return exporter, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
