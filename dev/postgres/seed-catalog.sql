\set ON_ERROR_STOP on
BEGIN;
SET LOCAL ROLE catalog_migrator;
INSERT INTO public.products (id, title, unit_price_minor, currency, published)
VALUES ('p1', 'Tea', 1250, 'RUB', true),
       ('free', 'Free', 0, 'RUB', true),
       ('hidden', 'Hidden', 100, 'RUB', false)
ON CONFLICT (id) DO UPDATE
SET title = EXCLUDED.title,
    unit_price_minor = EXCLUDED.unit_price_minor,
    currency = EXCLUDED.currency,
    published = EXCLUDED.published;
UPDATE public.products SET display_title = 'Tea 100 g' WHERE id = 'p1';
COMMIT;
