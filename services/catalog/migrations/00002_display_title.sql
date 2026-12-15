-- +goose Up
SET LOCAL lock_timeout = '2s';
ALTER TABLE public.products ADD COLUMN display_title text
    CHECK (display_title IS NULL OR btrim(display_title) <> '');

-- +goose Down
SET LOCAL lock_timeout = '2s';
ALTER TABLE public.products DROP COLUMN display_title;
