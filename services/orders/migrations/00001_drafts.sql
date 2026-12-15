-- +goose Up
-- Store the accepted catalog snapshot so replays do not depend on Catalog.
CREATE TABLE public.drafts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    buyer_id text NOT NULL CHECK (octet_length(buyer_id) BETWEEN 1 AND 128),
    request_key text NOT NULL CHECK (octet_length(request_key) BETWEEN 1 AND 128),
    product_id text NOT NULL CHECK (octet_length(product_id) BETWEEN 1 AND 128),
    title text NOT NULL CHECK (btrim(title) <> ''),
    unit_price_minor bigint NOT NULL CHECK (unit_price_minor >= 0),
    currency text NOT NULL CHECK (currency = 'RUB'),
    UNIQUE (buyer_id, request_key)
);

GRANT SELECT, INSERT ON public.drafts TO orders_app;

-- +goose Down
DROP TABLE public.drafts;
