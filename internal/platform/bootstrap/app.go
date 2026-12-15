package bootstrap

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"os"
	"sync"

	"example.com/shop/internal/platform/logging"
	"example.com/shop/internal/platform/observe"
	"example.com/shop/internal/platform/server"
)

type Config struct {
	server.Settings
	service, collector string
}

func Load(service, defaultAdmin string, prerequisites ...func() error) (Config, error) {
	settings, err := server.Load(defaultAdmin)
	slog.SetDefault(logging.Logger(os.Stdout, service, settings.Version, settings.Level))
	log.SetOutput(io.Discard)
	if err != nil {
		return Config{}, err
	}
	for _, load := range prerequisites {
		if err := load(); err != nil {
			return Config{}, err
		}
	}
	collector, err := server.CollectorEndpoint(settings.Local)
	if err != nil {
		return Config{}, err
	}
	return Config{Settings: settings, service: service, collector: collector}, nil
}

func (c Config) ExportEnabled() bool {
	return c.collector != ""
}

type API struct {
	Addr      string
	Transport server.Transport
	Ready     func(context.Context) error
}

type App struct {
	admission *server.Admission
	workers   []func(context.Context)
	clients   []server.Step
	database  server.Step
}

func (a *App) Admission() *server.Admission { return a.admission }

func (a *App) AddWorker(run func(context.Context)) {
	a.workers = append(a.workers, run)
}

func (a *App) OnShutdown(step server.Step) {
	a.clients = append(a.clients, step)
}

func (a *App) CloseClient(name string, client io.Closer) {
	a.OnShutdown(server.Step{Name: name, Run: func(context.Context) error {
		if client.Close() != nil {
			slog.Warn(name + " close failed")
		}
		return nil
	}})
}

func (a *App) CloseDatabase(step server.Step) {
	a.database = step
}

func Run(ctx context.Context, cfg Config, build func(context.Context, *App) (API, error)) (err error) {
	startup, cancel := context.WithTimeout(ctx, cfg.StartupTimeout)
	defer cancel()
	flush, err := observe.Start(startup, cfg.service, cfg.Version, cfg.collector)
	if err != nil {
		return errors.New("telemetry initialization failed")
	}
	app := App{admission: server.NewAdmission(cfg.MaxInFlight)}
	var drain, join server.Step
	defer func() {
		steps := append([]server.Step{drain, join}, app.clients...)
		steps = append(steps, observe.FlushStep(flush), app.database)
		err = errors.Join(err, server.Shutdown(cfg.ShutdownTimeout, steps...))
	}()

	api, err := build(startup, &app)
	if err == nil && api.Transport != nil && cfg.ExportEnabled() {
		if observe.RegisterAdmission(app.Admission()) != nil {
			err = errors.New("telemetry initialization failed")
		}
	}
	var listeners *server.Listeners
	if err == nil {
		switch {
		case api.Ready == nil:
			err = errors.New("readiness check required")
		case api.Addr == "" && api.Transport == nil:
			listeners, err = server.ListenAdmin(startup, cfg.AdminAddr, api.Ready)
		case api.Addr == "":
			err = errors.New("API address required")
		default:
			listeners, err = server.Listen(startup, api.Addr, cfg.AdminAddr, api.Transport, api.Ready)
		}
	}
	cancel()
	if err != nil {
		if api.Transport != nil {
			api.Transport.Stop()
		}
		return err
	}
	drain = listeners.DrainStep(cfg.ReadinessDrainDelay)
	if len(app.workers) > 0 {
		work, stop := context.WithCancel(ctx)
		defer stop()
		var group sync.WaitGroup
		for _, run := range app.workers {
			group.Go(func() { run(work) })
		}
		join = server.Step{Name: "workers", Run: func(context.Context) error {
			group.Wait()
			return nil
		}}
	}
	return listeners.Serve(ctx)
}
