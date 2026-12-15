-- +goose Up
CREATE TABLE public.products (
    id text PRIMARY KEY CHECK (octet_length(id) BETWEEN 1 AND 128),
    title text NOT NULL CHECK (btrim(title) <> ''),
    unit_price_minor bigint NOT NULL CHECK (unit_price_minor >= 0),
    currency text NOT NULL CHECK (currency = 'RUB'),
    published boolean NOT NULL
);

GRANT SELECT ON public.products TO catalog_app;

-- +goose Down
DROP TABLE public.products;
