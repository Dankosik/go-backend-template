# __SERVICE__

Generated with the `__PROFILE__` profile. Run `__TEST__`. The sample accepts only `APP_ENV=local`. Use synthetic data on loopback.

__RUN__

Read [the profile guide](../../docs/add-service.md#service-profiles) for ports, dependencies, tests and shutdown behavior. Use `/livez` and `/readyz` on the admin listener. Set `OTEL_EXPORTER_OTLP_ENDPOINT` for telemetry export. The operation and `smoke.sh` belong to this service. Update both before changing the contract.

Assign an owner and define authentication, permissions, timeouts and recovery before enabling production. Roll back each command to the previous compatible image and configuration. Preserve existing database migrations.
