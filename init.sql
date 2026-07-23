-- Schema dan seed data untuk sample-order-service

CREATE TABLE IF NOT EXISTS products (
    id             VARCHAR(10)    PRIMARY KEY,
    name           VARCHAR(100)   NOT NULL,
    price          DECIMAL(10,2)  NOT NULL,
    stock          INTEGER        NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS orders (
    id             VARCHAR(20)    PRIMARY KEY,
    customer_id    VARCHAR(50)    NOT NULL,
    customer_tier  VARCHAR(20)    NOT NULL,
    product_id     VARCHAR(10)    NOT NULL REFERENCES products(id),
    quantity       INTEGER        NOT NULL,
    total          DECIMAL(10,2)  NOT NULL,
    payment_method VARCHAR(30)    NOT NULL,
    status         VARCHAR(20)    NOT NULL DEFAULT 'pending',
    created_at     TIMESTAMPTZ    NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_orders_customer_id  ON orders(customer_id);
CREATE INDEX IF NOT EXISTS idx_orders_status        ON orders(status);
CREATE INDEX IF NOT EXISTS idx_orders_created_at    ON orders(created_at);

-- Seed products
INSERT INTO products (id, name, price, stock) VALUES
    ('P001', 'Laptop Pro X1',        1299.99, 10),
    ('P002', 'Wireless Mouse',          29.99, 50),
    ('P003', 'USB-C Hub 7-in-1',        49.99, 30),
    ('P004', 'Mechanical Keyboard',     89.99, 15),
    ('P005', 'Monitor 4K 27-inch',    399.99,  8),
    ('P006', 'Webcam HD 1080p',         59.99, 25)
ON CONFLICT (id) DO NOTHING;
