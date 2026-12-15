\set ON_ERROR_STOP on
-- Local development fixtures; rerun to restore the canonical sample values.
BEGIN;
SET LOCAL ROLE catalog_migrator;
INSERT INTO public.products (id, title, unit_price_minor, currency, published)
VALUES ('p1', 'Чай', 1250, 'RUB', true),
       ('free', 'Бесплатно', 0, 'RUB', true),
       ('hidden', 'Скрытый', 100, 'RUB', false)
ON CONFLICT (id) DO UPDATE
SET title = EXCLUDED.title,
    unit_price_minor = EXCLUDED.unit_price_minor,
    currency = EXCLUDED.currency,
    published = EXCLUDED.published;
UPDATE public.products SET display_title = 'Чай 100 г' WHERE id = 'p1';
COMMIT;
