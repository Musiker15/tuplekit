-- Sample data for the development databases.
CREATE SCHEMA shop;

CREATE TABLE shop.customers (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        text NOT NULL,
    email       text NOT NULL UNIQUE,
    country     char(2) NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE shop.customers IS 'Customers of the sample shop';

CREATE TABLE shop.products (
    id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name    text NOT NULL,
    price   numeric(10, 2) NOT NULL CHECK (price >= 0),
    tags    text[] NOT NULL DEFAULT '{}',
    details jsonb
);

CREATE TABLE shop.orders (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    customer_id bigint NOT NULL REFERENCES shop.customers (id),
    product_id  bigint NOT NULL REFERENCES shop.products (id),
    quantity    integer NOT NULL CHECK (quantity > 0),
    ordered_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX orders_customer_idx ON shop.orders (customer_id);

CREATE VIEW shop.order_totals AS
SELECT o.customer_id, sum(o.quantity * p.price) AS total
FROM shop.orders o JOIN shop.products p ON p.id = o.product_id
GROUP BY o.customer_id;

INSERT INTO shop.customers (name, email, country)
SELECT 'Customer ' || g, 'customer' || g || '@example.com', (ARRAY['DE','AT','CH','US','FR'])[1 + g % 5]
FROM generate_series(1, 1000) AS g;

INSERT INTO shop.products (name, price, tags, details)
SELECT 'Product ' || g, round((random() * 200)::numeric, 2), ARRAY['tag' || g % 7],
       jsonb_build_object('color', (ARRAY['red','green','blue'])[1 + g % 3])
FROM generate_series(1, 200) AS g;

INSERT INTO shop.orders (customer_id, product_id, quantity)
SELECT 1 + g % 1000, 1 + g % 200, 1 + g % 5
FROM generate_series(1, 20000) AS g;

-- Names that must never be rendered as HTML.
CREATE TABLE shop."<img src=x onerror=alert(1)>" (id int PRIMARY KEY, "<b>col</b>" text);
INSERT INTO shop."<img src=x onerror=alert(1)>" VALUES (1, '<script>alert(1)</script>');
