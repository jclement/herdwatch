// herdwatch-gui is the desktop version of herdwatch: the same read-only view
// of herdr's agents, in a window, with themes. It collects with the same code
// as the terminal dashboard and runs the same three herdr commands.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/jclement/herdwatch/cmd/herdwatch-gui/server"
	"github.com/jclement/herdwatch/internal/herdr"
	"github.com/jclement/herdwatch/internal/watch"
)

var version = "dev"

func main() {
	cfg := watch.DefaultConfig()
	var (
		demo    = flag.Bool("demo", false, "show fake agents instead of reading herdr")
		serve   = flag.String("serve", "", "serve the page to a browser at this address (e.g. 127.0.0.1:7878) instead of opening a window")
		bin     = flag.String("herdr", "herdr", "herdr binary")
		showVer = flag.Bool("version", false, "print the version and exit")
	)
	flag.DurationVar(&cfg.Interval, "interval", cfg.Interval, "refresh interval")
	flag.DurationVar(&cfg.StallAfter, "stall", envDuration("HERDWATCH_STALL", cfg.StallAfter), "flag a working agent as stalled after this long without output (env HERDWATCH_STALL)")
	flag.Float64Var(&cfg.HotCPU, "hot-cpu", cfg.HotCPU, "CPU% at which a process tree counts as hot")
	flag.DurationVar(&cfg.HotFor, "hot-for", cfg.HotFor, "how long a tree must stay hot to be called runaway")
	hotMem := flag.Int("hot-mem", int(cfg.HotMem>>20), "MiB of memory at which a tree is runaway")
	flag.Parse()
	cfg.HotMem = uint64(*hotMem) << 20

	if *showVer {
		fmt.Println("herdwatch-gui", version)
		return
	}
	if cfg.Interval < 500*time.Millisecond {
		cfg.Interval = 500 * time.Millisecond
	}

	var collect server.Collect
	if *demo {
		d := &watch.Demo{Cfg: cfg}
		collect = func(context.Context) *watch.State { return d.Next() }
	} else {
		collect = watch.NewCollector(cfg, &herdr.Client{Bin: *bin}).Collect
	}
	srv := server.New(cfg, collect, server.PrefsPath())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go srv.Run(ctx)

	var err error
	if *serve != "" {
		err = serveBrowser(ctx, *serve, srv)
	} else {
		err = window(srv)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "herdwatch-gui:", err)
		os.Exit(1)
	}
}

// window opens the native window. The page is served in-process: there is
// no network listener.
func window(srv *server.Server) error {
	app := application.New(application.Options{
		Name:        "herdwatch",
		Description: "Read-only dashboard for agentic coding sessions in herdr",
		Assets:      application.AssetOptions{Handler: srv.Handler(false), DisableLogging: true},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Linux:       application.LinuxOptions{ProgramName: "herdwatch"},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "herdwatch",
		Width:            1360,
		Height:           880,
		MinWidth:         420,
		MinHeight:        360,
		BackgroundColour: application.NewRGB(0, 0, 0),
		URL:              "/",
	})
	return app.Run()
}

// serveBrowser serves the page on a loopback address until ctx ends.
func serveBrowser(ctx context.Context, addr string, srv *server.Server) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("--serve %s: only loopback addresses are allowed", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	fmt.Printf("herdwatch-gui: serving on http://%s/\n", ln.Addr())
	hs := &http.Server{Handler: srv.Handler(true), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	if err := hs.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
