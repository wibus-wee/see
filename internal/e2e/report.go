package e2e

import (
	"bytes"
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
	Operations []reportOperation
	Files      []reportFile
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

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"json":  reportJSON,
	"clock": reportTime,
	"seek":  reportSeek,
}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>See E2E run {{.RunID}}</title>
<style>
:root { color-scheme: light; --line:#d8dee7; --text:#17202a; --muted:#667085; --pass:#067647; --fail:#b42318; --run:#175cd3; --panel:#fff; --bg:#f5f7fa; }
* { box-sizing: border-box; }
body { margin: 0; background: var(--bg); color: var(--text); font: 14px/1.45 -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; }
header { padding: 18px 24px; background: var(--panel); border-bottom: 1px solid var(--line); display: flex; gap: 16px; align-items: center; flex-wrap: wrap; }
h1 { font-size: 18px; margin: 0; }
.meta { color: var(--muted); }
.pill { border-radius: 999px; color: white; font-weight: 650; padding: 4px 10px; }
.pill.pass { background: var(--pass); } .pill.fail { background: var(--fail); } .pill.running { background: var(--run); }
main { padding: 20px 24px 32px; }
.layout { display: grid; grid-template-columns: minmax(0, 2fr) minmax(300px, 1fr); gap: 18px; align-items: start; }
.panel { background: var(--panel); border: 1px solid var(--line); border-radius: 10px; overflow: hidden; }
.panel h2 { font-size: 14px; margin: 0; padding: 12px 14px; border-bottom: 1px solid var(--line); }
video { display: block; width: 100%; max-height: 72vh; background: #111; }
.no-video { padding: 28px; color: var(--muted); }
.stats { display: grid; grid-template-columns: repeat(3, 1fr); border-bottom: 1px solid var(--line); }
.stat { padding: 12px; border-right: 1px solid var(--line); } .stat:last-child { border-right: 0; }
.stat b { display: block; font-size: 20px; } .stat span { color: var(--muted); font-size: 12px; }
.error { margin: 12px 14px; padding: 10px; border-radius: 7px; color: var(--fail); background: #fef3f2; white-space: pre-wrap; }
.ops { margin-top: 18px; }
.op { border-top: 1px solid var(--line); padding: 10px 14px; }
.op:first-of-type { border-top: 0; }
.ophead { display: flex; align-items: center; gap: 9px; cursor: pointer; }
.ophead .seq { color: var(--muted); width: 34px; }
.ophead .name { font-weight: 650; flex: 1; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 13px; }
.badge { border-radius: 999px; padding: 2px 8px; font-size: 12px; font-weight: 650; }
.badge.pass { color: var(--pass); background: #ecfdf3; } .badge.fail { color: var(--fail); background: #fef3f2; } .badge.running { color: var(--run); background: #eff4ff; }
.seek { border: 1px solid var(--line); background: white; border-radius: 6px; padding: 2px 7px; color: #1849a9; cursor: pointer; }
.duration { color: var(--muted); min-width: 70px; text-align: right; }
.opdetail { margin: 8px 0 0 43px; display: none; }
.op.open .opdetail { display: block; }
pre { overflow: auto; background: #f8fafc; border: 1px solid var(--line); border-radius: 7px; padding: 9px; font-size: 12px; }
a { color: #175cd3; text-decoration: none; } a:hover { text-decoration: underline; }
.files { padding: 8px 14px 14px; }
.file { display: flex; justify-content: space-between; gap: 12px; padding: 6px 0; border-bottom: 1px solid #eef2f6; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.file:last-child { border-bottom: 0; }
.file .size { color: var(--muted); white-space: nowrap; }
@media (max-width: 900px) { .layout { grid-template-columns: 1fr; } }
</style>
</head>
<body>
<header>
  <h1>See E2E run {{.RunID}}</h1>
  {{if .Complete}}{{if .OK}}<span class="pill pass">passed</span>{{else}}<span class="pill fail">failed</span>{{end}}{{else}}<span class="pill running">incomplete</span>{{end}}
  <span class="meta">{{.GOOS}}/{{.GOARCH}} · {{clock .Started}} → {{clock .Finished}} UTC · {{.DurationMS}} ms</span>
</header>
<main>
<div class="layout">
  <section class="panel">
    <h2>Run video</h2>
    {{if .HasVideo}}<video id="run-video" controls preload="metadata" src="{{.Video}}"></video>{{else}}<div class="no-video">No encoded video artifact. Frames may remain under artifacts/video-frames when encoding failed.</div>{{end}}
  </section>
  <aside class="panel">
    <h2>Operations</h2>
    <div class="stats">
      <div class="stat"><b>{{.Passed}}</b><span>passed</span></div>
      <div class="stat"><b>{{.Failed}}</b><span>failed</span></div>
      <div class="stat"><b>{{.Running}}</b><span>incomplete</span></div>
    </div>
    {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
  </aside>
</div>

<section class="panel ops">
  <h2>Operation timeline</h2>
  {{range .Operations}}
  <article class="op" id="op-{{.Seq}}">
    <div class="ophead" onclick="this.parentElement.classList.toggle('open')">
      <span class="seq">#{{.Seq}}</span>
      <span class="name">{{.Name}}</span>
      {{if .CanSeek}}<button class="seek" data-seek="{{.Seek}}" type="button">{{seek .Seek}}</button>{{end}}
      <span class="badge {{.Status}}">{{.Status}}</span>
      <span class="duration">{{.DurationMS}} ms</span>
    </div>
    <div class="opdetail">
      {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
      {{if json .Params}}<h3>Params</h3><pre>{{json .Params}}</pre>{{end}}
      {{if json .Result}}<h3>Result</h3><pre>{{json .Result}}</pre>{{end}}
      {{if .Artifacts}}<h3>Artifacts</h3>{{range .Artifacts}}<div><a href="{{.Path}}">{{.Path}}</a> <span class="meta">{{.MediaType}}, {{.Bytes}} bytes</span></div>{{end}}{{end}}
    </div>
  </article>
  {{end}}
</section>

<section class="panel ops">
  <h2>Run files</h2>
  <div class="files">
  {{range .Files}}<div class="file"><a href="{{.Path}}">{{.Path}}</a><span class="size">{{.Bytes}} B</span></div>{{end}}
  </div>
</section>
</main>
<script>
const video = document.getElementById('run-video');
document.querySelectorAll('[data-seek]').forEach((button) => {
  button.addEventListener('click', (event) => {
    event.stopPropagation();
    if (!video) return;
    video.currentTime = Number(button.dataset.seek || 0);
    video.play();
  });
});
</script>
</body>
</html>`))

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
				Seq: ev.Seq, Name: ev.Name, Status: "running", Started: ev.Time, Params: ev.Params,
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
	model.Files, err = collectReportFiles(runDir)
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
