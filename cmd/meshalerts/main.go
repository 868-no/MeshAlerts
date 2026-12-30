// Command meshalerts collects messages from public services and publishes a
// summary on a Meshtastic channel.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the container image has no time-zone database

	"github.com/868-no/MeshAlerts/internal/ai"
	"github.com/868-no/MeshAlerts/internal/config"
	"github.com/868-no/MeshAlerts/internal/fetch"
	"github.com/868-no/MeshAlerts/internal/mesh"
	"github.com/868-no/MeshAlerts/internal/publish"
	"github.com/868-no/MeshAlerts/internal/sched"
	"github.com/868-no/MeshAlerts/internal/source"
	"github.com/868-no/MeshAlerts/internal/store"
)

// version is set at build time.
var version = "dev"

const (
	pruneEvery       = 6 * time.Hour
	itemRetention    = 7 * 24 * time.Hour
	publishRetention = 30 * 24 * time.Hour
	// healthyWithin is how recent the last successful fetch must be.
	healthyWithin = 30 * time.Minute
)

func main() {
	health := flag.Bool("healthcheck", false, "exit 0 if the service has fetched recently, 1 otherwise")
	debug := flag.Bool("debug", false, "log every fetch cycle and routing decision")
	channels := flag.Bool("channels", false, "connect to the node, list its channels and exit; sends nothing")
	send := flag.String("send", "", "send one text message on the configured channel and exit")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	var err error
	switch {
	case *health:
		err = healthcheck()
	case *channels:
		err = listChannels()
	case *send != "":
		err = sendOnce(*send)
	default:
		err = run(log)
	}
	if err != nil {
		log.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = st.Close() }()

	var sources []source.Source
	for _, s := range allSources(cfg) {
		if cfg.Enabled(s.Name()) {
			sources = append(sources, s)
		}
	}
	if len(sources) == 0 {
		return fmt.Errorf("no sources enabled")
	}

	var sender publish.Sender = publish.LogSender{Log: log}
	if !cfg.DryRun {
		link := mesh.NewLink(mesh.Config{Addr: cfg.NodeAddr, Channel: cfg.Channel, HopLimit: cfg.HopLimit}, log)
		// The link connects only to send. Check once now so a wrong address
		// or channel name shows up in the log at start-up.
		go func() {
			if link.Check(ctx) == nil {
				log.Info("the node is reachable", "addr", cfg.NodeAddr, "channel", cfg.Channel)
			}
		}()
		sender = link
	}

	opts := publish.DefaultOptions()
	opts.MaxBytes = cfg.MaxBytes
	opts.MinGap = cfg.MinGap
	opts.DigestEvery = cfg.DigestEvery
	opts.Location = cfg.Location
	pub := &publish.Publisher{Opts: opts, Sender: sender, Records: st, Log: log, Now: time.Now}
	if cfg.AI.URL != "" {
		pub.Rewriter = ai.New(cfg.AI.URL, cfg.AI.Model, cfg.AI.Token, cfg.AI.Timeout, st, log)
	}

	events := make(chan store.Event)
	go pub.Run(ctx, events)
	go prune(ctx, st, log)

	client := fetch.New(fmt.Sprintf("MeshAlerts/%s (%s)", version, cfg.Contact), st)
	client.HostHeaders = map[string]map[string]string{
		// Each of these providers asks for its own identification format.
		"api.politiloggen.politiet.no": {"User-Agent": fmt.Sprintf("PolitiloggenIntegration MeshAlerts (%s)", cfg.Contact)},
		"api.entur.io":                 {"ET-Client-Name": "meshalerts-meshalerts"},
	}

	log.Info("starting", "version", version, "sources", len(sources), "dry_run", cfg.DryRun, "ai", cfg.AI.URL != "")
	s := &sched.Scheduler{Store: st, Client: client, Events: events, Log: log, Now: time.Now}
	s.Run(ctx, sources)
	log.Info("stopped")
	return nil
}

func allSources(cfg config.Config) []source.Source {
	return []source.Source{
		&source.Nodvarsel{Keywords: source.TrondelagPlaces},
		&source.MetAlerts{County: cfg.County},
		&source.Politiloggen{District: "Trøndelag"},
		&source.Tensio{},
		&source.NVEWarning{Kind: "flood", County: cfg.County, Location: cfg.Location},
		&source.NVEWarning{Kind: "landslide", County: cfg.County, Location: cfg.Location},
		&source.Avalanche{Regions: []string{"3022"}, Location: cfg.Location},
		&source.Water{Teams: waterTeams},
		&source.Entur{Dataset: "ATB"},
	}
}

// waterTeams are the Trøndelag municipalities found in Gemini Varsling, by
// team name. See sources/trondheim-water.md for how they were found; most
// had published no notices when added.
var waterTeams = map[string]string{
	"trondheimvarsling":     "Trondheim",
	"stjordalvarsling":      "Stjørdal",
	"naroysundvarsling":     "Nærøysund",
	"froyavarsling":         "Frøya",
	"rennebuvarsling":       "Rennebu",
	"midtregauldalvarsling": "Midtre Gauldal",
	"melhusvarsling":        "Melhus",
	"skaunvarsling":         "Skaun",
	"malvikvarsling":        "Malvik",
	"frostavarsling":        "Frosta",
	"indrefosenvarsling":    "Indre Fosen",
	"heimvarsling":          "Heim",
	"hitravarsling":         "Hitra",
	"orlandvarsling":        "Ørland",
	"afjordvarsling":        "Åfjord",
	"orklandvarsling":       "Orkland",
}

func prune(ctx context.Context, st *store.Store, log *slog.Logger) {
	t := time.NewTicker(pruneEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if err := st.Prune(ctx, now.Add(-itemRetention), now.Add(-publishRetention)); err != nil {
				log.Warn("prune", "error", err)
			}
		}
	}
}

// listChannels shows which channels the node has, to help pick the one to
// send on. It only reads.
func listChannels() error {
	addr := os.Getenv("MESHALERTS_NODE_ADDR")
	if addr == "" {
		return fmt.Errorf("MESHALERTS_NODE_ADDR is not set")
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, "4403")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	list, err := mesh.Channels(ctx, addr)
	if err != nil {
		return err
	}
	for _, ch := range list {
		role, name := "secondary", ch.Name
		if ch.Primary {
			role = "primary"
		}
		if name == "" {
			name = "(default name of the modem preset)"
		}
		fmt.Printf("%d  %-9s  %s\n", ch.Index, role, name)
	}
	return nil
}

// sendOnce transmits a single message, for testing the node connection.
func sendOnce(text string) error {
	if os.Getenv("MESHALERTS_NODE_ADDR") == "" || os.Getenv("MESHALERTS_CHANNEL") == "" {
		return fmt.Errorf("MESHALERTS_NODE_ADDR and MESHALERTS_CHANNEL must be set")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c, err := mesh.Dial(ctx, mesh.Config{Addr: cfg.NodeAddr, Channel: cfg.Channel, HopLimit: cfg.HopLimit})
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	confirmed, err := c.SendTextConfirmed(ctx, text)
	if err != nil {
		return err
	}
	if confirmed {
		fmt.Printf("sent %d bytes on %q; the node confirmed it queued the message\n", len(text), cfg.Channel)
	} else {
		fmt.Printf("sent %d bytes on %q; the node accepted the data but did not report queue status\n", len(text), cfg.Channel)
	}
	return nil
}

// healthcheck is what the container's health check runs. It only reads the
// database, so it works alongside the running service.
func healthcheck() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := store.Open(ctx, os.Getenv("MESHALERTS_DB"))
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	last, err := st.LastSuccess(ctx)
	if err != nil {
		return err
	}
	if age := time.Since(last); last.IsZero() || age > healthyWithin {
		return fmt.Errorf("no successful fetch in the last %s", healthyWithin)
	}
	return nil
}
