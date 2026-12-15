\set ON_ERROR_STOP on
CREATE ROLE catalog_migrator LOGIN PASSWORD 'catalog_migrator';
CREATE ROLE orders_migrator LOGIN PASSWORD 'orders_migrator';
CREATE ROLE catalog_app LOGIN PASSWORD 'catalog_app';
CREATE ROLE orders_app LOGIN PASSWORD 'orders_app';

CREATE DATABASE catalog;
CREATE DATABASE orders;
REVOKE ALL ON DATABASE postgres, template1, catalog, orders FROM PUBLIC;
GRANT CONNECT ON DATABASE catalog TO catalog_migrator, catalog_app;
GRANT CONNECT ON DATABASE orders TO orders_migrator, orders_app;

\connect catalog
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO catalog_migrator;
GRANT USAGE ON SCHEMA public TO catalog_app;

\connect orders
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO orders_migrator;
GRANT USAGE ON SCHEMA public TO orders_app;
