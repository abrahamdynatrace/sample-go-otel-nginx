package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var dbTracer = otel.Tracer("order-service/db")

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(ctx context.Context) (*Store, error) {
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable pool_max_conns=10",
		getEnv("DB_HOST", "localhost"),
		getEnv("DB_PORT", "5432"),
		getEnv("DB_USER", "postgres"),
		getEnv("DB_PASSWORD", "postgres"),
		getEnv("DB_NAME", "orderdb"),
	)

	var pool *pgxpool.Pool
	var err error
	for attempt := 1; attempt <= 10; attempt++ {
		pool, err = pgxpool.New(ctx, dsn)
		if err == nil {
			if pingErr := pool.Ping(ctx); pingErr == nil {
				slog.Info("Database connected", "host", getEnv("DB_HOST", "localhost"), "attempt", attempt)
				return &Store{pool: pool}, nil
			}
			pool.Close()
		}
		slog.Info("Waiting for database...", "attempt", attempt, "error", err)
		time.Sleep(2 * time.Second)
	}
	return nil, fmt.Errorf("failed to connect to database after 10 attempts: %w", err)
}

func (s *Store) Close() {
	s.pool.Close()
}

// ── Products ──────────────────────────────────────────────────────────────────

func (s *Store) GetProducts(ctx context.Context) ([]Product, error) {
	ctx, span := dbTracer.Start(ctx, "db.products.list",
		trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()

	span.SetAttributes(
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", "SELECT"),
		attribute.String("db.sql.table", "products"),
		attribute.String("db.statement", "SELECT id,name,price,stock FROM products"),
	)

	rows, err := s.pool.Query(ctx, "SELECT id, name, price, stock FROM products ORDER BY id")
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	defer rows.Close()

	var products []Product
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return nil, err
		}
		products = append(products, p)
	}

	span.SetAttributes(attribute.Int("db.result_count", len(products)))
	return products, nil
}

func (s *Store) GetProductByID(ctx context.Context, id string) (*Product, error) {
	ctx, span := dbTracer.Start(ctx, "db.products.get_by_id",
		trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()

	span.SetAttributes(
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", "SELECT"),
		attribute.String("db.sql.table", "products"),
		attribute.String("product.id", id),
	)

	var p Product
	err := s.pool.QueryRow(ctx,
		"SELECT id, name, price, stock FROM products WHERE id = $1", id,
	).Scan(&p.ID, &p.Name, &p.Price, &p.Stock)

	if errors.Is(err, pgx.ErrNoRows) {
		span.SetStatus(codes.Error, "product not found")
		return nil, errNotFound
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}

	return &p, nil
}

// ── Orders ────────────────────────────────────────────────────────────────────

func (s *Store) CreateOrder(ctx context.Context, order Order) error {
	ctx, span := dbTracer.Start(ctx, "db.orders.insert",
		trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()

	span.SetAttributes(
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", "INSERT"),
		attribute.String("db.sql.table", "orders"),
		attribute.String("order.id", order.ID),
	)

	_, err := s.pool.Exec(ctx,
		`INSERT INTO orders
			(id, customer_id, customer_tier, product_id, quantity, total, payment_method, status, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		order.ID, order.CustomerID, order.CustomerTier, order.ProductID,
		order.Quantity, order.Total, order.PaymentMethod, order.Status, order.CreatedAt,
	)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	return nil
}

func (s *Store) GetOrderByID(ctx context.Context, id string) (*Order, error) {
	ctx, span := dbTracer.Start(ctx, "db.orders.get_by_id",
		trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()

	span.SetAttributes(
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", "SELECT"),
		attribute.String("db.sql.table", "orders"),
		attribute.String("order.id", id),
	)

	var o Order
	err := s.pool.QueryRow(ctx,
		`SELECT id, customer_id, customer_tier, product_id, quantity, total,
		        payment_method, status, created_at
		 FROM orders WHERE id = $1`, id,
	).Scan(&o.ID, &o.CustomerID, &o.CustomerTier, &o.ProductID,
		&o.Quantity, &o.Total, &o.PaymentMethod, &o.Status, &o.CreatedAt)

	if errors.Is(err, pgx.ErrNoRows) {
		span.SetStatus(codes.Error, "order not found")
		return nil, errNotFound
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	return &o, nil
}
