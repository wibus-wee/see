package e2e

import (
	"encoding/json"
	"os"
	"time"

	gopsprocess "github.com/shirou/gopsutil/v4/process"
)

const processResourceSampleInterval = 500 * time.Millisecond

// processResourceSample is one ndjson row in a generation's resources file.
// Rows with aggregate=false describe one process. Rows with aggregate=true
// describe the whole process tree rooted at the supervised child, so readers
// can filter either view without another evidence file.
type processResourceSample struct {
	Time             time.Time `json:"time"`
	ProcessName      string    `json:"processName"`
	Generation       int       `json:"generation"`
	Aggregate        bool      `json:"aggregate"`
	PID              int32     `json:"pid"`
	ParentPID        int32     `json:"parentPID,omitempty"`
	Executable       string    `json:"executable,omitempty"`
	RSSBytes         uint64    `json:"rssBytes"`
	VMSBytes         uint64    `json:"vmsBytes"`
	UserCPUSeconds   float64   `json:"userCPUSeconds"`
	SystemCPUSeconds float64   `json:"systemCPUSeconds"`
	Threads          int32     `json:"threads"`
	Processes        int       `json:"processes,omitempty"`
}

type processResourceSampler struct {
	file     *os.File
	done     chan struct{}
	finished chan struct{}
}

func startProcessResourceSampler(file *os.File, processName string, generation int, pid int) *processResourceSampler {
	s := &processResourceSampler{file: file, done: make(chan struct{}), finished: make(chan struct{})}
	go s.run(processName, generation, int32(pid))
	return s
}

func (s *processResourceSampler) stop() {
	close(s.done)
	<-s.finished
	s.file.Close()
}

func (s *processResourceSampler) run(processName string, generation int, pid int32) {
	defer close(s.finished)
	enc := json.NewEncoder(s.file)
	enc.SetEscapeHTML(false)
	ticker := time.NewTicker(processResourceSampleInterval)
	defer ticker.Stop()
	for {
		if !writeProcessResourceSample(enc, processName, generation, pid, time.Now().UTC()) {
			return
		}
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}
	}
}

func writeProcessResourceSample(enc *json.Encoder, processName string, generation int, pid int32, at time.Time) bool {
	root, err := gopsprocess.NewProcess(pid)
	if err != nil {
		return true
	}
	processes := resourceProcessTree(root)
	rows := make([]processResourceSample, 0, len(processes)+1)
	aggregate := processResourceSample{
		Time: at, ProcessName: processName, Generation: generation,
		Aggregate: true, PID: pid, Executable: processName, Processes: len(processes),
	}
	for _, item := range processes {
		row, ok := sampleOneResourceProcess(item, at, processName, generation)
		if !ok {
			continue
		}
		rows = append(rows, row)
		aggregate.RSSBytes += row.RSSBytes
		aggregate.VMSBytes += row.VMSBytes
		aggregate.UserCPUSeconds += row.UserCPUSeconds
		aggregate.SystemCPUSeconds += row.SystemCPUSeconds
		aggregate.Threads += row.Threads
	}
	if len(rows) == 0 {
		return true
	}
	if ppid, err := root.Ppid(); err == nil {
		aggregate.ParentPID = ppid
	}
	rows = append(rows, aggregate)
	for _, row := range rows {
		if err := enc.Encode(row); err != nil {
			return false
		}
	}
	return true
}

func resourceProcessTree(root *gopsprocess.Process) []*gopsprocess.Process {
	out := []*gopsprocess.Process{root}
	seen := map[int32]bool{root.Pid: true}
	for i := 0; i < len(out); i++ {
		children, err := out[i].Children()
		if err != nil {
			continue
		}
		for _, child := range children {
			if !seen[child.Pid] {
				seen[child.Pid] = true
				out = append(out, child)
			}
		}
	}
	return out
}

func sampleOneResourceProcess(item *gopsprocess.Process, at time.Time, processName string, generation int) (processResourceSample, bool) {
	row := processResourceSample{
		Time: at, ProcessName: processName, Generation: generation, PID: item.Pid,
	}
	if ppid, err := item.Ppid(); err == nil {
		row.ParentPID = ppid
	}
	if name, err := item.Name(); err == nil {
		row.Executable = name
	}
	memory, memoryErr := item.MemoryInfo()
	if memoryErr == nil && memory != nil {
		row.RSSBytes = memory.RSS
		row.VMSBytes = memory.VMS
	}
	times, timesErr := item.Times()
	if timesErr == nil && times != nil {
		row.UserCPUSeconds = times.User
		row.SystemCPUSeconds = times.System
	}
	if threads, err := item.NumThreads(); err == nil {
		row.Threads = threads
	}
	return row, memoryErr == nil || timesErr == nil
}
