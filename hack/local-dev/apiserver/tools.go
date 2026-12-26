//go:build tools

// Package apiserver pins the Kubernetes API server and etcd that the local stack runs, so that
// hack/local-stack.sh can build both from source on a machine where no binaries are at hand.
package apiserver

import (
	_ "go.etcd.io/etcd/server/v3"
	_ "k8s.io/kubernetes/cmd/kube-apiserver"
)
