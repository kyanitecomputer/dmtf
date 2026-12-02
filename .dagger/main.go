// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

// Dagger CI module for dmtf.
//
// The generated Dagger SDK glue (dagger.gen.go, internal/) is not committed;
// run `dagger develop` once to regenerate it before invoking these functions.
//
// Usage (from the dmtf repo root):
//
//	dagger call check       # everything below
//	dagger call fmt         # gofmt -l reports nothing
//	dagger call vet         # go vet ./...
//	dagger call test        # go test -race ./...
//	dagger call test-386    # go test ./... on a 32-bit target
//	dagger call tamago      # build every package with the TamaGo compiler
package main

import (
	"context"
	"fmt"
	"strings"

	"dagger/dmtf/internal/dagger"
)

const (
	// goImage matches the go directive in go.mod.
	goImage = "golang:1.26-bookworm"

	// The TamaGo compiler release Cairn builds with. The tarball unpacks to
	// /usr/local/tamago-go.
	tamagoGoURL = "https://github.com/usbarmory/tamago-go/releases/download/tamago-go1.27.1/tamago-go1.27.1.linux-amd64.tar.gz"
	tamagoGoBin = "/usr/local/tamago-go/bin"
)

// Dmtf is the Dagger module root.
type Dmtf struct{}

func (m *Dmtf) goContainer(src *dagger.Directory) *dagger.Container {
	return dag.Container().
		From(goImage).
		WithMountedCache("/go/pkg/mod", dag.CacheVolume("dmtf-go-mod")).
		WithMountedCache("/root/.cache/go-build", dag.CacheVolume("dmtf-go-build")).
		WithEnvVariable("GOTOOLCHAIN", "local").
		WithDirectory("/src", src).
		WithWorkdir("/src")
}

// Fmt fails if any Go file is not gofmt-formatted.
func (m *Dmtf) Fmt(
	ctx context.Context,
	// +defaultPath="."
	// +ignore=[".dagger", "go.work", "go.work.sum", "bin"]
	src *dagger.Directory,
) error {
	out, err := m.goContainer(src).
		WithExec([]string{"gofmt", "-l", "."}).
		Stdout(ctx)
	if err != nil {
		return err
	}
	if files := strings.TrimSpace(out); files != "" {
		return fmt.Errorf("files not formatted with gofmt:\n%s", files)
	}
	return nil
}

// Vet runs go vet ./...
func (m *Dmtf) Vet(
	ctx context.Context,
	// +defaultPath="."
	// +ignore=[".dagger", "go.work", "go.work.sum", "bin"]
	src *dagger.Directory,
) error {
	_, err := m.goContainer(src).
		WithExec([]string{"go", "vet", "./..."}).
		Sync(ctx)
	return err
}

// Test runs go test -race ./... on the host architecture.
func (m *Dmtf) Test(
	ctx context.Context,
	// +defaultPath="."
	// +ignore=[".dagger", "go.work", "go.work.sum", "bin"]
	src *dagger.Directory,
) error {
	_, err := m.goContainer(src).
		WithExec([]string{"go", "test", "-race", "-count=1", "./..."}).
		Sync(ctx)
	return err
}

// Test386 runs go test ./... with GOARCH=386 to catch overflow and narrowing
// that a 64-bit int hides.
func (m *Dmtf) Test386(
	ctx context.Context,
	// +defaultPath="."
	// +ignore=[".dagger", "go.work", "go.work.sum", "bin"]
	src *dagger.Directory,
) error {
	_, err := m.goContainer(src).
		WithEnvVariable("GOARCH", "386").
		WithExec([]string{"go", "test", "-count=1", "./..."}).
		Sync(ctx)
	return err
}

// Tamago builds every package with the TamaGo compiler for GOOS=tamago
// GOARCH=arm64, the target Cairn runs on.
func (m *Dmtf) Tamago(
	ctx context.Context,
	// +defaultPath="."
	// +ignore=[".dagger", "go.work", "go.work.sum", "bin"]
	src *dagger.Directory,
) error {
	_, err := m.goContainer(src).
		WithMountedFile("/tmp/tamago-go.tar.gz", dag.HTTP(tamagoGoURL)).
		WithExec([]string{"tar", "-xzf", "/tmp/tamago-go.tar.gz", "-C", "/"}).
		WithEnvVariable("PATH", tamagoGoBin+":${PATH}", dagger.ContainerWithEnvVariableOpts{Expand: true}).
		WithEnvVariable("GOOS", "tamago").
		WithEnvVariable("GOARCH", "arm64").
		WithExec([]string{"go", "build", "./..."}).
		Sync(ctx)
	return err
}

// Check runs Fmt, Vet, Test, Test386 and Tamago.
func (m *Dmtf) Check(
	ctx context.Context,
	// +defaultPath="."
	// +ignore=[".dagger", "go.work", "go.work.sum", "bin"]
	src *dagger.Directory,
) (string, error) {
	steps := []struct {
		name string
		run  func(context.Context, *dagger.Directory) error
	}{
		{"fmt", m.Fmt},
		{"vet", m.Vet},
		{"test", m.Test},
		{"test-386", m.Test386},
		{"tamago", m.Tamago},
	}
	var done []string
	for _, s := range steps {
		if err := s.run(ctx, src); err != nil {
			return strings.Join(done, "\n"), fmt.Errorf("%s: %w", s.name, err)
		}
		done = append(done, s.name+": ok")
	}
	return strings.Join(done, "\n"), nil
}
