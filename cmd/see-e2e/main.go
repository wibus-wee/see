package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"see/internal/e2e"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "see-e2e:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: see-e2e probe -socket PATH [-out DIR] [-window ID]")
	}
	switch os.Args[1] {
	case "probe":
		return probe(os.Args[2:])
	default:
		return fmt.Errorf("unknown command %q", os.Args[1])
	}
}

func probe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	socket := fs.String("socket", "", "automation socket path")
	out := fs.String("out", filepath.Join(os.TempDir(), "see-e2e-runs"), "parent directory for the run")
	window := fs.Int("window", 0, "window ID, or 0 for the focused window")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket == "" {
		return errors.New("probe needs -socket")
	}

	client, err := e2e.Dial(*socket)
	if err != nil {
		return err
	}
	defer client.Close()

	runDir := filepath.Join(*out, time.Now().UTC().Format("20060102T150405.000000000Z"))
	recorder, err := e2e.NewRecorder(runDir)
	if err != nil {
		return err
	}
	var runErr error
	defer func() {
		if err := recorder.Finish(runErr); err != nil {
			fmt.Fprintln(os.Stderr, "see-e2e: finish trace:", err)
		}
	}()

	runner := e2e.NewRunner(e2e.ClientDriver{Client: client}, recorder)
	ctx := context.Background()

	windows, err := e2e.Do(ctx, runner, e2e.WindowsOp{})
	if err != nil {
		runErr = err
		return err
	}
	if _, err := e2e.Do(ctx, runner, e2e.IdleOp{Window: *window, TimeoutMS: 10_000}); err != nil {
		runErr = err
		return err
	}
	tree, err := e2e.Do(ctx, runner, e2e.TreeOp{Window: *window})
	if err != nil {
		runErr = err
		return err
	}
	capture, err := e2e.Do(ctx, runner, e2e.CaptureOp{Window: *window, Label: "probe"})
	if err != nil {
		runErr = err
		return err
	}

	summary := struct {
		RunDir    string `json:"runDir"`
		Windows   int    `json:"windows"`
		TreeNodes int    `json:"treeNodes"`
		Tree      string `json:"tree"`
		Capture   string `json:"capture"`
	}{
		RunDir:    recorder.Dir(),
		Windows:   len(windows.Windows),
		TreeNodes: len(tree.Tree.Nodes),
		Tree:      tree.Artifact.Path,
		Capture:   capture.Artifact.Path,
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		runErr = err
		return err
	}
	fmt.Println(string(data))
	return nil
}
