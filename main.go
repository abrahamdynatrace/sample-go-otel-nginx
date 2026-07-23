package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	oasdk "github.com/Dynatrace/OneAgent-SDK-for-Go/sdk"
)

var (
	tracer      = otel.Tracer("order-service")
	dtSDK       = oasdk.CreateInstance()
	errNotFound = errors.New("not found")
)

// ── Models ────────────────────────────────────────────────────────────────────

type Product struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Stock int     `json:"stock"`
}

type Order struct {
	ID            string    `json:"id"`
	CustomerID    string    `json:"customer_id"`
	CustomerTier  string    `json:"customer_tier"`
	ProductID     string    `json:"product_id"`
	Quantity      int       `json:"quantity"`
	Total         float64   `json:"total"`
	PaymentMethod string    `json:"payment_method"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

type CreateOrderRequest struct {
	CustomerID    string `json:"customer_id"`
	CustomerTier  string `json:"customer_tier"`
	ProductID     string `json:"product_id"`
	Quantity      int    `json:"quantity"`
	PaymentMethod string `json:"payment_method"`
}

// ── Server ────────────────────────────────────────────────────────────────────

type Server struct {
	store *Store
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func (s *Server) logWithDT(ctx context.Context, msg string, args ...any) {
	meta := dtSDK.GetEnrichmentMetadata()
	for k, v := range meta {
		args = append(args, k, v)
	}
	slog.InfoContext(ctx, msg, args...)
}

func respondJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func generateID() string {
	return fmt.Sprintf("%06d", rand.Intn(900000)+100000)
}

// ── Handlers ──────────────────────────────────────────────────────────────────

func (s *Server) healthHandler(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, map[string]string{
		"status":  "healthy",
		"service": getEnv("SERVICE_NAME", "sample-order-service"),
		"db":      "postgresql",
	})
}

func (s *Server) listProductsHandler(w http.ResponseWriter, r *http.Request) {
	products, err := s.store.GetProducts(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "Failed to list products", "error", err)
		respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}
	s.logWithDT(r.Context(), "Products listed", "count", len(products))
	respondJSON(w, http.StatusOK, products)
}

func (s *Server) getProductHandler(w http.ResponseWriter, r *http.Request) {
	productID := r.PathValue("id")

	trace.SpanFromContext(r.Context()).SetAttributes(
		attribute.String("product.id", productID),
	)

	product, err := s.store.GetProductByID(r.Context(), productID)
	if errors.Is(err, errNotFound) {
		respondJSON(w, http.StatusNotFound, map[string]string{"error": "product not found: " + productID})
		return
	}
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}

	s.logWithDT(r.Context(), "Product fetched", "product_id", productID, "product_name", product.Name)
	respondJSON(w, http.StatusOK, product)
}

func (s *Server) createOrderHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rootSpan := trace.SpanFromContext(ctx)

	var req CreateOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	rootSpan.SetAttributes(
		attribute.String("enduser.id", req.CustomerID),
		attribute.String("customer.tier", req.CustomerTier),
		attribute.String("product.id", req.ProductID),
		attribute.String("payment.method", req.PaymentMethod),
		attribute.Int("order.quantity", req.Quantity),
	)

	product, err := s.store.GetProductByID(ctx, req.ProductID)
	if errors.Is(err, errNotFound) {
		rootSpan.SetAttributes(attribute.String("order.failure_reason", "invalid_product"))
		respondJSON(w, http.StatusBadRequest, map[string]string{"error": "product not found: " + req.ProductID})
		return
	}
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}

	total := product.Price * float64(req.Quantity)
	// ✅ Set attribute SAAT span dibuat (bukan belakangan) — supaya OneAgent
	// span sensor melihatnya pada saat ingest dan bisa dipakai untuk
	// span capture rule / request attribute.
	_, paySpan := tracer.Start(ctx, "payment.gateway.charge",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("payment.method", req.PaymentMethod),
			attribute.String("payment.provider", "stripe"),
			attribute.Float64("payment.amount", total),
			attribute.String("payment.currency", "USD"),
		),
	)
	time.Sleep(time.Duration(rand.Intn(150)+50) * time.Millisecond)

	if rand.Intn(10) == 0 {
		paySpan.SetStatus(codes.Error, "payment declined by gateway")
		paySpan.End()
		rootSpan.SetStatus(codes.Error, "order creation failed")
		rootSpan.SetAttributes(attribute.String("order.status", "payment_failed"))
		respondJSON(w, http.StatusPaymentRequired, map[string]string{"error": "payment declined"})
		return
	}
	paySpan.SetStatus(codes.Ok, "")
	paySpan.End()

	orderID := "ORD-" + generateID()
	order := Order{
		ID:            orderID,
		CustomerID:    req.CustomerID,
		CustomerTier:  req.CustomerTier,
		ProductID:     req.ProductID,
		Quantity:      req.Quantity,
		Total:         total,
		PaymentMethod: req.PaymentMethod,
		Status:        "confirmed",
		CreatedAt:     time.Now(),
	}

	if err := s.store.CreateOrder(ctx, order); err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save order"})
		return
	}

	rootSpan.SetAttributes(
		attribute.String("order.id", orderID),
		attribute.String("order.status", "confirmed"),
		attribute.Float64("order.total", total),
	)

	// ✅ Emit span khusus dengan SEMUA attribute bisnis di-set SAAT span start
	// (via WithAttributes). Attribute yang di-set setelah span start ditandai
	// "initial value not set" oleh OneAgent dan TIDAK bisa dipakai untuk span
	// capture rule → request attribute. Span ini memastikan semua nilai final
	// hadir di span creation sehingga bisa jadi request attribute.
	_, bizSpan := tracer.Start(ctx, "order.finalize",
		trace.WithAttributes(
			attribute.String("enduser.id", req.CustomerID),
			attribute.String("customer.tier", req.CustomerTier),
			attribute.String("product.id", req.ProductID),
			attribute.String("payment.method", req.PaymentMethod),
			attribute.Int("order.quantity", req.Quantity),
			attribute.String("order.id", orderID),
			attribute.Float64("order.total", total),
			attribute.String("order.status", "confirmed"),
		),
	)
	bizSpan.End()

	s.logWithDT(ctx, "Order created",
		"order_id", orderID,
		"customer_id", req.CustomerID,
		"customer_tier", req.CustomerTier,
		"product_id", req.ProductID,
		"total", total,
		"payment_method", req.PaymentMethod,
	)

	respondJSON(w, http.StatusCreated, order)
}

func (s *Server) getOrderHandler(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("id")

	trace.SpanFromContext(r.Context()).SetAttributes(
		attribute.String("order.id", orderID),
	)

	order, err := s.store.GetOrderByID(r.Context(), orderID)
	if errors.Is(err, errNotFound) {
		respondJSON(w, http.StatusNotFound, map[string]string{"error": "order not found: " + orderID})
		return
	}
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
		return
	}

	s.logWithDT(r.Context(), "Order fetched", "order_id", orderID, "status", order.Status)
	respondJSON(w, http.StatusOK, order)
}

// ── Main ──────────────────────────────────────────────────────────────────────

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdownOTel, err := initOTelProvider(ctx)
	if err != nil {
		slog.Error("Failed to init OTel", "error", err)
		os.Exit(1)
	}
	defer func() {
		if err := shutdownOTel(context.Background()); err != nil {
			slog.Error("OTel shutdown error", "error", err)
		}
	}()

	store, err := NewStore(ctx)
	if err != nil {
		slog.Error("Failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	srv := &Server{store: store}
	port := getEnv("PORT", "8080")

	mux := http.NewServeMux()
	mux.Handle("GET /health",        otelhttp.NewHandler(http.HandlerFunc(srv.healthHandler),       "health.check"))
	mux.Handle("GET /products",      otelhttp.NewHandler(http.HandlerFunc(srv.listProductsHandler), "products.list"))
	mux.Handle("GET /products/{id}", otelhttp.NewHandler(http.HandlerFunc(srv.getProductHandler),   "products.get"))
	mux.Handle("POST /orders",       otelhttp.NewHandler(http.HandlerFunc(srv.createOrderHandler),  "orders.create"))
	mux.Handle("GET /orders/{id}",   otelhttp.NewHandler(http.HandlerFunc(srv.getOrderHandler),     "orders.get"))

	httpSrv := &http.Server{
		Addr:         ":" + port,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	slog.Info("Server started",
		"port", port,
		"service", getEnv("SERVICE_NAME", "sample-order-service"),
		"db_host", getEnv("DB_HOST", "localhost"),
	)

	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("Shutting down gracefully...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpSrv.Shutdown(shutdownCtx)
	slog.Info("Server stopped")
}
