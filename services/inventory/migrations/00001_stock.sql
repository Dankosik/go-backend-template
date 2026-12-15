-- +goose Up
CREATE TABLE public.stock (
    product_id text PRIMARY KEY,
    units_on_hand bigint NOT NULL CHECK (units_on_hand >= 0)
);
INSERT INTO public.stock (product_id, units_on_hand) VALUES ('p1', 7), ('p2', 0);
GRANT SELECT ON public.stock TO inventory_app;

-- +goose Down
DROP TABLE public.stock;
