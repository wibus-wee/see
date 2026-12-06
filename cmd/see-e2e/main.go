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
		return errors.New("usage: see-e2e probe -socket PATH [-out DIR] [-window ID]\n       see-e2e restart-probe -app PATH [-out DIR] [-socket PATH] [-window ID] [-- APP_ARGS...]")
	}
	switch os.Args[1] {
	case "probe":
		return probe(os.Args[2:])
	case "restart-probe":
		return restartProbe(os.Args[2:])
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

	runner := e2e.NewRunner(e2e.NewSocketDriver(*socket), recorder)
	ctx := context.Background()

	probed, err := probeOnce(ctx, runner, *window, "probe")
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
		Windows:   probed.Windows,
		TreeNodes: probed.TreeNodes,
		Tree:      probed.Tree,
		Capture:   probed.Capture,
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		runErr = err
		return err
	}
	fmt.Println(string(data))
	return nil
}

func restartProbe(args []string) error {
	fs := flag.NewFlagSet("restart-probe", flag.ContinueOnError)
	app := fs.String("app", "", "application binary to launch")
	out := fs.String("out", filepath.Join(os.TempDir(), "see-e2e-runs"), "parent directory for the run")
	socket := fs.String("socket", "", "automation socket path, or a socket inside the run directory")
	window := fs.Int("window", 0, "window ID, or 0 for the focused window")
	useHostHome := fs.Bool("use-host-home", false, "use the host home instead of an isolated run home")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *app == "" {
		return errors.New("restart-probe needs -app")
	}

	runDir := filepath.Join(*out, time.Now().UTC().Format("20060102T150405.000000000Z"))
	if *socket == "" {
		*socket = filepath.Join(runDir, "automation.sock")
	}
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

	processes, err := e2e.NewProcessSupervisor(runDir)
	if err != nil {
		runErr = err
		return err
	}
	defer processes.Close()

	driver := e2e.NewSocketDriver(*socket)
	runner := e2e.NewRunner(driver, recorder)
	runner.Processes = processes
	ctx := context.Background()

	launch, err := e2e.Do(ctx, runner, e2e.LaunchOp{
		ProcessName: "app",
		Path:        *app,
		Args:        fs.Args(),
		Socket:      *socket,
		UseHostHome: *useHostHome,
	})
	if err != nil {
		runErr = err
		return err
	}
	before, err := probeOnce(ctx, runner, *window, "before-restart")
	if err != nil {
		runErr = err
		return err
	}
	killed, err := e2e.Do(ctx, runner, e2e.KillOp{ProcessName: "app"})
	if err != nil {
		runErr = err
		return err
	}
	relaunched, err := e2e.Do(ctx, runner, e2e.RelaunchOp{ProcessName: "app"})
	if err != nil {
		runErr = err
		return err
	}
	after, err := probeOnce(ctx, runner, *window, "after-restart")
	if err != nil {
		runErr = err
		return err
	}
	cleanup, err := e2e.Do(ctx, runner, e2e.KillOp{ProcessName: "app"})
	if err != nil {
		runErr = err
		return err
	}

	summary := struct {
		RunDir      string       `json:"runDir"`
		Launch      int          `json:"launchGeneration"`
		Kill        int          `json:"killGeneration"`
		Relaunch    int          `json:"relaunchGeneration"`
		CleanupKill int          `json:"cleanupKillGeneration"`
		Before      probeSummary `json:"before"`
		After       probeSummary `json:"after"`
	}{
		RunDir:      recorder.Dir(),
		Launch:      launch.Generation,
		Kill:        killed.Generation,
		Relaunch:    relaunched.Generation,
		CleanupKill: cleanup.Generation,
		Before:      before,
		After:       after,
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		runErr = err
		return err
	}
	fmt.Println(string(data))
	return nil
}

type probeSummary struct {
	Windows   int    `json:"windows"`
	TreeNodes int    `json:"treeNodes"`
	Tree      string `json:"tree"`
	Capture   string `json:"capture"`
}

func probeOnce(ctx context.Context, runner *e2e.Runner, window int, label string) (probeSummary, error) {
	windows, err := e2e.Do(ctx, runner, e2e.WindowsOp{})
	if err != nil {
		return probeSummary{}, err
	}
	if _, err := e2e.Do(ctx, runner, e2e.IdleOp{Window: window, TimeoutMS: 10_000}); err != nil {
		return probeSummary{}, err
	}
	tree, err := e2e.Do(ctx, runner, e2e.TreeOp{Window: window})
	if err != nil {
		return probeSummary{}, err
	}
	capture, err := e2e.Do(ctx, runner, e2e.CaptureOp{Window: window, Label: label})
	if err != nil {
		return probeSummary{}, err
	}
	return probeSummary{
		Windows:   len(windows.Windows),
		TreeNodes: len(tree.Tree.Nodes),
		Tree:      tree.Artifact.Path,
		Capture:   capture.Artifact.Path,
	}, nil
}
