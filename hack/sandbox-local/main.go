package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"k8s.io/client-go/discovery"
)

func main() {
	var o options
	flag.BoolVar(&o.kind, "kind", false, "create a new disposable kind cluster")
	flag.StringVar(&o.agentArchive, "agent-archive", "", "load a local paprika-sandbox-agent:local image archive and run actual containers in the Kind console")
	flag.BoolVar(&o.serve, "serve", false, "keep the private cluster and its provider running until interrupted")
	flag.StringVar(&o.root, "repo", ".", "Paprika checkout containing config and hack/sandbox-local")
	flag.StringVar(&o.assets, "assets", os.Getenv("KUBEBUILDER_ASSETS"), "directory containing kube-apiserver, etcd and kubectl")
	flag.StringVar(&o.consoleDir, "console-dir", "", "with -serve, host the exported console from this directory on loopback")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := runLab(ctx, o, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runLab(ctx context.Context, o options, out, info io.Writer) (result error) {
	if path := os.Getenv("PAPRIKA_AGENT_SPAN_FILE"); path != "" {
		tp, err := startTraceCapture(path)
		if err != nil {
			return err
		}
		// Flush the captured spans even when the lab was cancelled.
		defer func() { result = errors.Join(result, tp.Shutdown(context.WithoutCancel(ctx))) }()
	}
	root, err := filepath.Abs(o.root)
	if err != nil {
		return fmt.Errorf("resolve repository: %w", err)
	}
	o.root = root
	if err = o.configureConsole(root); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "paprika-sandbox-local-")
	if err != nil {
		return fmt.Errorf("create private working directory: %w", err)
	}
	defer func() { result = errors.Join(result, os.RemoveAll(dir)) }()
	c, err := newCluster(ctx, o, dir)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, c.stop()) }()
	return c.run(ctx, o, out, info)
}

func (o *options) configureConsole(root string) error {
	if o.agentArchive != "" && (!o.kind || !o.serve || o.consoleDir == "") {
		return errors.New("-agent-archive requires -kind -serve -console-dir")
	}
	if o.consoleDir != "" {
		if !o.serve {
			return errors.New("-console-dir requires -serve")
		}
		if !filepath.IsAbs(o.consoleDir) {
			o.consoleDir = filepath.Join(root, o.consoleDir)
		}
		if _, statErr := os.Stat(filepath.Join(o.consoleDir, "dashboard", "workloads", "index.html")); statErr != nil {
			return fmt.Errorf("read exported Workloads page (build ui first): %w", statErr)
		}
	}
	return nil
}

func (c *cluster) run(ctx context.Context, o options, out, info io.Writer) error {
	lab, err := newSmoke(c)
	if err != nil {
		return err
	}
	if o.agentArchive != "" {
		provider, err := startAgentProvider(ctx, c, o, lab.emulator.api)
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintf(info, "Agent lab kubeconfig: %s\n", c.kubeconfig); err != nil {
			return fmt.Errorf("print lab kubeconfig path: %w", err)
		}
		return lab.serveConsole(ctx, o.consoleDir, info, provider.step)
	}
	return lab.runEmulated(ctx, c, o, out, info)
}

func (lab *smoke) runEmulated(ctx context.Context, c *cluster, o options, out, info io.Writer) error {
	d, err := discovery.NewDiscoveryClientForConfig(c.cfg)
	if err != nil {
		return fmt.Errorf("create discovery client: %w", err)
	}
	version, err := d.ServerVersion()
	if err != nil {
		return fmt.Errorf("read Kubernetes version: %w", err)
	}
	r, err := lab.exercise(ctx, c, o)
	if err != nil {
		return err
	}
	r.Kubernetes = version.GitVersion
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(r); err != nil {
		return fmt.Errorf("write smoke receipt: %w", err)
	}
	if !o.serve {
		return nil
	}
	if _, err = fmt.Fprintf(info, "Local admin access while this process runs: kubectl --kubeconfig %q -n %s get sandboxes,sandboxruns,configmaps\n", c.kubeconfig, namespace); err != nil {
		return fmt.Errorf("print local kubectl command: %w", err)
	}
	if o.consoleDir != "" {
		return lab.serveConsole(ctx, o.consoleDir, info, lab.emulator.step)
	}
	return serve(ctx, lab.emulator.step)
}

func serve(ctx context.Context, step func(context.Context) error) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := step(ctx); err != nil && ctx.Err() == nil {
				return err
			}
		}
	}
}
