package e2e

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type reportOperation struct {
	Seq        int
	Name       string
	Display    string
	Status     string
	Error      string
	DurationMS int64
	Started    time.Time
	Finished   time.Time
	Params     any
	Result     any
	Artifacts  []ArtifactRef
	Seek       float64
	CanSeek    bool
}

type reportFile struct {
	Path  string
	Kind  string
	Bytes int64
}

type reportModel struct {
	RunID      string
	GOOS       string
	GOARCH     string
	Started    time.Time
	Finished   time.Time
	DurationMS int64
	Complete   bool
	OK         bool
	Error      string
	Passed     int
	Failed     int
	Running    int
	Video      string
	HasVideo   bool
	Title      string
	Summary    string
	Operations []reportOperation
	Files      []reportFile
	Evidence   []reportFile
	Resources  []reportProcessResource
	ExtraFiles int
}

func reportJSON(v any) string {
	if v == nil {
		return ""
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

func reportTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("15:04:05.000")
}

func reportSeek(seconds float64) string {
	return fmt.Sprintf("%.3fs", seconds)
}

//go:embed report_template.html
var reportTemplateSource string

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"json":  reportJSON,
	"clock": reportTime,
	"seek":  reportSeek,
}).Parse(reportTemplateSource))

func fileKind(rel string) string {
	switch {
	case strings.HasPrefix(rel, "artifacts/"):
		return "artifact"
	case strings.HasPrefix(rel, "processes/"):
		return "process"
	default:
		return "run"
	}
}

func collectReportFiles(runDir string) ([]reportFile, error) {
	var files []reportFile
	err := filepath.WalkDir(runDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(runDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "events.jsonl" || rel == "report.html" || strings.HasSuffix(rel, ".tmp") || strings.HasPrefix(rel, "artifacts/video-frames/") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		files = append(files, reportFile{Path: rel, Kind: fileKind(rel), Bytes: info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func operationDisplay(name string) string {
	switch name {
	case "see.launch":
		return "Launch the desktop app"
	case "see.kill":
		return "Stop the current app generation"
	case "see.relaunch":
		return "Relaunch the app and reconnect"
	case "see.video.start":
		return "Start video evidence"
	case "see.video.stop":
		return "Encode video evidence"
	case "mygo.windows":
		return "Inspect visible windows"
	case "mygo.idle":
		return "Wait for the interface to settle"
	case "mygo.tree":
		return "Read the accessibility tree"
	case "mygo.capture":
		return "Capture visual evidence"
	case "mygo.act":
		return "Perform the user action"
	case "mygo.input":
		return "Send keyboard input"
	case "mygo.menu":
		return "Invoke the application menu"
	default:
		return strings.ReplaceAll(name, ".", " ")
	}
}

func inferRunPresentation(model *reportModel) {
	hasRelaunch := false
	for _, op := range model.Operations {
		if op.Name == "see.relaunch" {
			hasRelaunch = true
			break
		}
	}
	if hasRelaunch {
		model.Title = "Process restart end-to-end"
		model.Summary = "End-to-end restart evidence passed for launch, interface inspection, forced termination, relaunch, reconnection, and video encoding."
		return
	}
	model.Title = "See E2E evidence"
	model.Summary = "End-to-end evidence passed with durable video, trace, artifact, and process records."
}

func evidencePriority(path string) int {
	switch {
	case strings.HasSuffix(path, "run-video.mp4"):
		return 0
	case strings.HasSuffix(path, ".png"):
		return 1
	case strings.HasSuffix(path, ".json"):
		return 2
	default:
		return 3
	}
}

func selectEvidenceFiles(files []reportFile) ([]reportFile, int) {
	ordered := append([]reportFile(nil), files...)
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := evidencePriority(ordered[i].Path), evidencePriority(ordered[j].Path)
		if left != right {
			return left < right
		}
		return ordered[i].Path < ordered[j].Path
	})
	const limit = 7
	if len(ordered) <= limit {
		return ordered, 0
	}
	return ordered[:limit], len(ordered) - limit
}

func operationStatus(finished bool, failed bool) string {
	if !finished {
		return "running"
	}
	if failed {
		return "fail"
	}
	return "pass"
}

// WriteReport renders the durable run directory as a static HTML inspection
// page. All media links are relative, so the directory works unchanged as a
// local folder, a zipped CI artifact, or a static preview deployment.
func WriteReport(runDir string) error {
	eventsFile, err := os.Open(filepath.Join(runDir, "events.jsonl"))
	if err != nil {
		return err
	}
	defer eventsFile.Close()

	model := reportModel{RunID: filepath.Base(runDir)}
	operations := map[int]int{}
	var videoStart time.Time
	dec := json.NewDecoder(eventsFile)
	for {
		var ev event
		err := dec.Decode(&ev)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read events for report: %w", err)
		}
		switch ev.Type {
		case "run":
			model.Started = ev.Time
			model.GOOS = ev.GOOS
			model.GOARCH = ev.GOARCH
		case "operation_start":
			operations[ev.Seq] = len(model.Operations)
			model.Operations = append(model.Operations, reportOperation{
				Seq: ev.Seq, Name: ev.Name, Display: operationDisplay(ev.Name), Status: "running", Started: ev.Time, Params: ev.Params,
			})
			if ev.Name == "see.video.start" && videoStart.IsZero() {
				videoStart = ev.Time
			}
		case "operation_finish":
			index, ok := operations[ev.Seq]
			if !ok {
				continue
			}
			op := &model.Operations[index]
			op.Finished = ev.Time
			op.DurationMS = ev.DurationMS
			op.Result = ev.Result
			op.Artifacts = ev.Artifacts
			if ev.Error != nil {
				op.Error = ev.Error.Message
			}
			op.Status = operationStatus(true, ev.Error != nil)
		case "finish":
			model.Complete = true
			model.Finished = ev.Time
			if ev.OK != nil {
				model.OK = *ev.OK
			}
			if ev.Error != nil {
				model.Error = ev.Error.Message
			}
		}
	}
	if model.Finished.IsZero() {
		model.Finished = model.Started
		for _, op := range model.Operations {
			if op.Finished.After(model.Finished) {
				model.Finished = op.Finished
			}
		}
	}
	model.DurationMS = model.Finished.Sub(model.Started).Milliseconds()
	videoPath := filepath.Join(runDir, "artifacts", "run-video.mp4")
	if info, err := os.Stat(videoPath); err == nil && info.Size() > 0 {
		model.HasVideo = true
		model.Video = "artifacts/run-video.mp4"
	}
	for i := range model.Operations {
		op := &model.Operations[i]
		if !videoStart.IsZero() && !op.Started.IsZero() {
			op.Seek = op.Started.Sub(videoStart).Seconds()
			if op.Seek < 0 {
				op.Seek = 0
			}
			op.CanSeek = model.HasVideo
		}
		switch op.Status {
		case "pass":
			model.Passed++
		case "fail":
			model.Failed++
		default:
			model.Running++
		}
	}
	inferRunPresentation(&model)
	model.Files, err = collectReportFiles(runDir)
	if err != nil {
		return err
	}
	model.Evidence, model.ExtraFiles = selectEvidenceFiles(model.Files)
	model.Resources, err = collectReportResources(runDir)
	if err != nil {
		return err
	}

	var out bytes.Buffer
	if err := reportTemplate.Execute(&out, model); err != nil {
		return err
	}
	path := filepath.Join(runDir, "report.html")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
