package ops

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

const gateProfilePattern = `^[A-Za-z0-9_.-]+$`

const gateOutputChunkSize = 1024

// RunGate runs one gate profile. The function arguments are the effects, and
// RunGate calls them in order. now is the clock sample the shell supplies;
// this package does not read the clock, git, the filesystem, or the process
// table. stdout and stderr are the lines the shell prints. skip is set when
// the configured command itself failed and the shell must not wrap a second
// command-failure envelope.
func RunGate(
	profile, gatesFile, actions, runID, repo string,
	now func() int64,
	head func() (string, error),
	show func(sha string) (blob []byte, absent bool, err error),
	dirty func() (bool, error),
	worker func() (id, logPath string, err error),
	openLog func(profile string) (path string, w io.WriteCloser, err error),
	run func(command []string) error,
	readLog func(path string) (body []byte, abs string, err error),
	record func(workerID, logPath string, ev GateEvidence) error,
) (stdout, stderr string, err error, skip bool) {
	if err = rejectProfile(profile); err != nil {
		return "", "", err, false
	}
	loaded, err := loadGate(profile, gatesFile, head, show, dirty, worker)
	if err != nil {
		return "", "", err, false
	}
	return runLoaded(loaded, actions, runID, repo, now, openLog, run, readLog, record)
}

type loadedGate struct {
	profile  string
	command  []string
	head     string
	before   bool
	workerID string
	logPath  string
	dirty    func() (bool, error)
	headFn   func() (string, error)
}

func rejectProfile(profile string) error {
	if profileValid(profile) {
		return nil
	}
	return invalidProfile(profile)
}

func loadGate(
	profile, gatesFile string,
	head func() (string, error),
	show func(string) ([]byte, bool, error),
	dirty func() (bool, error),
	worker func() (string, string, error),
) (loadedGate, error) {
	sha, err := head()
	if err != nil {
		return loadedGate{}, fmt.Errorf("resolve HEAD: %w", err)
	}
	blob, absent, err := show(sha)
	if err != nil {
		return loadedGate{}, fmt.Errorf("load %s at HEAD: %w", gatesFile, err)
	}
	profiles, err := profilesFrom(blob, absent, gatesFile)
	if err != nil {
		return loadedGate{}, err
	}
	command, err := commandFor(profile, profiles)
	if err != nil {
		return loadedGate{}, err
	}
	before, err := dirty()
	if err != nil {
		return loadedGate{}, fmt.Errorf("check working tree: %w", err)
	}
	id, logPath, err := worker()
	if err != nil {
		return loadedGate{}, err
	}
	return loadedGate{
		profile:  profile,
		command:  command,
		head:     sha,
		before:   before,
		workerID: id,
		logPath:  logPath,
		dirty:    dirty,
		headFn:   head,
	}, nil
}

func profilesFrom(blob []byte, absent bool, gatesFile string) (map[string][]string, error) {
	if absent {
		return map[string][]string{}, nil
	}
	commands, err := parseGateCommands(blob, gatesFile)
	if err != nil {
		return nil, fmt.Errorf("load %s at HEAD: %w", gatesFile, err)
	}
	return commands, nil
}

func parseGateCommands(data []byte, gatesFile string) (map[string][]string, error) {
	var gates map[string]struct {
		Command []string `json:"command"`
	}
	if err := json.Unmarshal(data, &gates); err != nil {
		return nil, fmt.Errorf("parse %s: %w", gatesFile, err)
	}
	out := make(map[string][]string, len(gates))
	for name, gate := range gates {
		out[name] = append([]string(nil), gate.Command...)
	}
	return out, nil
}

func commandFor(profile string, profiles map[string][]string) ([]string, error) {
	command, ok := profiles[profile]
	if !ok {
		if len(profiles) == 0 {
			return nil, noGates()
		}
		return nil, fmt.Errorf("gate profile %q is not configured", profile)
	}
	if len(command) == 0 {
		return nil, fmt.Errorf("gate profile %q has an empty command", profile)
	}
	return append([]string(nil), command...), nil
}

func runLoaded(
	st loadedGate,
	actions, runID, repo string,
	now func() int64,
	openLog func(string) (string, io.WriteCloser, error),
	run func([]string) error,
	readLog func(string) ([]byte, string, error),
	record func(string, string, GateEvidence) error,
) (stdout, stderr string, err error, skip bool) {
	path, w, err := openLog(st.profile)
	if err != nil {
		return "", "", err, false
	}
	defer closeGateLog(w, &stderr)
	start := now()
	runErr := run(st.command)
	end := now()
	afterDirty, err := st.dirty()
	if err != nil {
		return "", "", fmt.Errorf("recheck working tree: %w", err), false
	}
	afterHEAD, err := st.headFn()
	if err != nil {
		return "", "", fmt.Errorf("recheck HEAD: %w", err), false
	}
	body, abs, err := readLog(path)
	if err != nil {
		return "", "", err, false
	}
	if runErr == nil && vacuousZeroTestOutput(body) {
		runErr = errVacuousZeroTests
	}
	ev := gateEvidence(st, actions, runID, repo, start, end, runErr, afterDirty, afterHEAD, body, abs)
	if err = record(st.workerID, st.logPath, ev); err != nil {
		return "", "", fmt.Errorf("record gate evidence: %w", err), false
	}
	return finishGate(st.profile, gateExitCode(runErr), path, gateUncommitted(st.before, afterDirty, st.head, afterHEAD), runErr)
}

func closeGateLog(w io.WriteCloser, stderr *string) {
	if w == nil {
		return
	}
	if err := w.Close(); err != nil {
		*stderr += fmt.Sprintf("warning: close gate log: %v\n", err)
	}
}

func finishGate(profile string, exit int, path string, uncommitted bool, runErr error) (stdout, stderr string, err error, skip bool) {
	stdout = fmt.Sprintf("gate %s exit=%d log=%s\n", profile, exit, path)
	if uncommitted {
		stderr = "warning: dirty tree — gate evidence recorded as uncommitted (not citable)\n"
	}
	if runErr != nil {
		err = fmt.Errorf("gate %s exited %d: %w", profile, exit, runErr)
		skip = true
	}
	return stdout, stderr, err, skip
}

func profileValid(profile string) bool {
	return regexp.MustCompile(gateProfilePattern).MatchString(profile)
}

func invalidProfile(profile string) error {
	return fmt.Errorf("invalid gate profile %q: must match %s", profile, gateProfilePattern)
}

func noGates() error {
	return errors.New("no gates configured: add a gates map to gates.json (arm gate run is opt-in)")
}

func gateUncommitted(before, after bool, head, afterHEAD string) bool {
	return before || after || head != afterHEAD
}

var errVacuousZeroTests = errors.New("vacuous gate: command reported zero tests")

func vacuousZeroTestOutput(body []byte) bool {
	text := strings.ToLower(string(body))
	return strings.Contains(text, "no tests ran") || strings.Contains(text, "collected 0 items")
}

func gateExitCode(runErr error) int {
	if runErr == nil {
		return 0
	}
	var coder interface{ ExitCode() int }
	if errors.As(runErr, &coder) {
		return coder.ExitCode()
	}
	return 1
}

func gateEvidence(
	st loadedGate,
	actions, runID, repo string,
	start, end int64,
	runErr error,
	afterDirty bool,
	afterHEAD string,
	body []byte,
	abs string,
) GateEvidence {
	head, tail := gateOutputExcerpt(body)
	sum := sha256.Sum256(body)
	ci, gotID, gotRepo := actionsCI(actions, runID, repo)
	return GateEvidence{
		Profile:           st.profile,
		Command:           append([]string(nil), st.command...),
		HeadSHA:           st.head,
		Start:             start,
		End:               end,
		Exit:              gateExitCode(runErr),
		Uncommitted:       gateUncommitted(st.before, afterDirty, st.head, afterHEAD),
		CI:                ci,
		ActionsRunID:      gotID,
		ActionsRepository: gotRepo,
		OutputHash:        hex.EncodeToString(sum[:]),
		OutputHead:        head,
		OutputTail:        tail,
		LogPath:           abs,
	}
}

func actionsCI(actions, runID, repo string) (bool, string, string) {
	if actions != "true" {
		return false, "", ""
	}
	runID = strings.TrimSpace(runID)
	repo = strings.TrimSpace(repo)
	if runID == "" || repo == "" {
		return false, "", ""
	}
	if strings.ContainsAny(runID, " \t\r\n") || strings.ContainsAny(repo, " \t\r\n") {
		return false, "", ""
	}
	return true, runID, repo
}

func gateOutputExcerpt(output []byte) (head, tail string) {
	if len(output) <= gateOutputChunkSize*2 {
		return string(output), ""
	}
	headEnd := gateOutputChunkSize
	for headEnd > 0 && !utf8.RuneStart(output[headEnd]) {
		headEnd--
	}
	tailStart := len(output) - gateOutputChunkSize
	for tailStart < len(output) && !utf8.RuneStart(output[tailStart]) {
		tailStart++
	}
	return string(output[:headEnd]), string(output[tailStart:])
}
