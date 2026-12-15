# Catalog

Владеет данными о товарах и [схемой gRPC](../../api/proto/shop/catalog/v1/catalog.proto). Метод `shop.catalog.v1.CatalogService/GetProduct` читает только опубликованные товары. Отсутствующий и скрытый товар дают одинаковый `NOT_FOUND`. Пустой или некорректный ID даёт `INVALID_ARGUMENT`. Цена в копейках, ноль допустим. Поле `title` сохраняется для старых клиентов. `display_title` передаётся при наличии.

Для локального запуска достаточно `just up`, `just migrate catalog`, `just seed`, `just run catalog`. БД catalog, роль `catalog_app` имеет SELECT на `public.products`. Мигратор `catalog_migrator` выполняет DDL отдельно. Перед обновлением до версии с `display_title` примените миграцию 00002. Прежняя версия может работать с расширенной схемой.

У процесса `GRPC_ADDR=127.0.0.1:9090` и `ADMIN_ADDR=127.0.0.1:8081`. Входящий RPC ограничен двумя секундами и 64 КиБ на сообщение. В режиме `APP_ENV=production` нужны проверяемый TLS PostgreSQL, доверенный клиентский сертификат, собственный сертификат сервера и HTTPS для включённого OTLP. Доверенный CA должен быть выделен авторизованным клиентам этого сервиса. Внешнюю политику доступа определяет продукт.

## Общие настройки обоих процессов

| Переменная | Значение или требование |
|---|---|
| `APP_ENV` | Обязательный профиль. `local` для примера |
| `DATABASE_URL` | DSN своей БД с правами приложения |
| `DB_MAX_CONNS` | 10 по умолчанию, от 1 до 1024. Для ограниченного времени запуска параметры DSN `pool_min_conns` и `pool_min_idle_conns` должны быть нулевыми |
| `LOG_LEVEL`, `SERVICE_VERSION` | `info`, `dev` |
| `STARTUP_TIMEOUT`, `SHUTDOWN_TIMEOUT` | 5s, 10s. Положительные длительности до 5m |
| `TLS_CA_FILE`, `TLS_CERT_FILE`, `TLS_KEY_FILE` | Все три пути для mTLS gRPC. Только локально можно не задавать все три |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Базовый URL OTLP/HTTP. Пустое значение отключает экспорт |

Доступность БД контролирует `/readyz`. Для диагностики проверьте гистограмму `rpc.server.call.duration` и статус RPC. Тесты запускаются командами `just test catalog` и `just integration`.
