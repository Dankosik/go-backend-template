-- +goose Up
CREATE TABLE public.blocked_names (name text PRIMARY KEY);
INSERT INTO public.blocked_names (name) VALUES ('Blocked');
GRANT SELECT ON public.blocked_names TO "__SERVICE___app";

-- +goose Down
DROP TABLE public.blocked_names;
