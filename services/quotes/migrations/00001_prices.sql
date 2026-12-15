-- +goose Up
CREATE TABLE public.prices (
    product_id text PRIMARY KEY,
    unit_minor bigint NOT NULL CHECK (unit_minor BETWEEN 0 AND 1000000000)
);
INSERT INTO public.prices (product_id, unit_minor) VALUES ('p1', 1250), ('p2', 3500);
GRANT SELECT ON public.prices TO quotes_app;

-- +goose Down
DROP TABLE public.prices;
