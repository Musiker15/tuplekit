-- Sample data for the development databases.
CREATE DATABASE IF NOT EXISTS shop;
GRANT ALL PRIVILEGES ON shop.* TO 'tuplekit'@'%';
USE shop;

CREATE TABLE customers (
    id         BIGINT AUTO_INCREMENT PRIMARY KEY,
    name       VARCHAR(200) NOT NULL,
    email      VARCHAR(200) NOT NULL UNIQUE,
    country    CHAR(2) NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
) COMMENT = 'Customers of the sample shop';

CREATE TABLE products (
    id      BIGINT AUTO_INCREMENT PRIMARY KEY,
    name    VARCHAR(200) NOT NULL,
    price   DECIMAL(10, 2) NOT NULL CHECK (price >= 0),
    details JSON
);

CREATE TABLE orders (
    id          BIGINT AUTO_INCREMENT PRIMARY KEY,
    customer_id BIGINT NOT NULL,
    product_id  BIGINT NOT NULL,
    quantity    INT NOT NULL CHECK (quantity > 0),
    ordered_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (customer_id) REFERENCES customers (id),
    FOREIGN KEY (product_id) REFERENCES products (id),
    INDEX orders_customer_idx (customer_id)
);

CREATE VIEW order_totals AS
SELECT o.customer_id, SUM(o.quantity * p.price) AS total
FROM orders o JOIN products p ON p.id = o.product_id
GROUP BY o.customer_id;

INSERT INTO customers (name, email, country)
SELECT CONCAT('Customer ', seq), CONCAT('customer', seq, '@example.com'), ELT(1 + seq % 5, 'DE', 'AT', 'CH', 'US', 'FR')
FROM seq_1_to_1000;

INSERT INTO products (name, price, details)
SELECT CONCAT('Product ', seq), ROUND(RAND() * 200, 2), JSON_OBJECT('color', ELT(1 + seq % 3, 'red', 'green', 'blue'))
FROM seq_1_to_200;

INSERT INTO orders (customer_id, product_id, quantity)
SELECT 1 + seq % 1000, 1 + seq % 200, 1 + seq % 5
FROM seq_1_to_20000;

-- Names that must never be rendered as HTML.
CREATE TABLE `<img src=x onerror=alert(1)>` (id INT PRIMARY KEY, `<b>col</b>` TEXT);
INSERT INTO `<img src=x onerror=alert(1)>` VALUES (1, '<script>alert(1)</script>');
