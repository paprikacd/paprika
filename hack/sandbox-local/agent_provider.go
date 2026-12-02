package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func startAgentProvider(ctx context.Context, c *cluster, o *options) error {
	if _, err := command(ctx, "kind", "load", "image-archive", o.agentArchive, "--name", filepath.Base(c.dir)); err != nil {
		return fmt.Errorf("load the local Paprika agent image: %w", err)
	}
	if _, err := c.kube(ctx, "apply", "-f", filepath.Join(o.root, "hack", "sandbox-local", "agent-fixture.yaml")); err != nil {
		return err
	}
	if _, err := c.kube(ctx, "-n", "paprika-agent-system", "wait", "--for=condition=Ready", "pod/paprika-agent", "--timeout=90s"); err != nil {
		logs, logErr := c.kube(ctx, "-n", "paprika-agent-system", "logs", "paprika-agent")
		if logErr != nil {
			return errors.Join(err, logErr)
		}
		return fmt.Errorf("start in-cluster agent: %w (%s)", err, logs)
	}
	data, err := json.Marshal(o.pools)
	if err != nil {
		return fmt.Errorf("encode compute pools: %w", err)
	}
	file := filepath.Join(c.dir, "pools.yaml")
	if err = os.WriteFile(file, data, 0600); err != nil {
		return fmt.Errorf("write compute pool config: %w", err)
	}
	if _, err = c.kube(ctx, "-n", "paprika-agent-system", "create", "configmap", "paprika-compute-pools", "--from-file=pools.yaml="+file); err != nil {
		return err
	}
	if _, err = c.kube(ctx, "apply", "-f", filepath.Join(o.root, "config", "samples", "sandbox-compute", "controller.yaml")); err != nil {
		return err
	}
	_, err = c.kube(ctx, "-n", "paprika-agent-system", "rollout", "status", "deployment/paprika-sandbox-compute", "--timeout=90s")
	return err
}
