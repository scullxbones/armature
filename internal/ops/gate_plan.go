package ops

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const gateProfilePattern = `^[A-Za-z0-9_.-]+$`

const gateOutputChunkSize = 1024

// GateRunFacts is the state the arm gate run shell has already loaded.
// Zero observation fields mean that load has not happened yet. The shell
// records each observation, calls PlanGateRun, and performs the one effect
// the plan names. The plan does not read the clock, git, or the filesystem.
type GateRunFacts struct {
	Profile   string
	GatesFile string

	HeadResolved bool
	HeadSHA      string

	LoadAttempted bool
	LoadErr       error
	Profiles      map[string][]string

	DirtyChecked bool
	BeforeDirty  bool

	WorkerResolved bool
	LogCreated     bool

	Ran    bool
	Start  int64
	End    int64
	RunErr error

	DirtyRechecked bool
	AfterDirty     bool

	HeadRechecked bool
	AfterHEAD     string

	LogRead     bool
	LogBytes    []byte
	AbsLog      string
	LogFilePath string

	// Actions values are the raw environment strings. The plan trims them.
	GitHubActions     string
	ActionsRunID      string
	ActionsRepository string

	Recorded bool
}

// GateRunPlan is the next effect for arm gate run. At most one effect flag
// is set. When none are set, the shell prints Stdout and Stderr and returns
// Err, using SkipFailure when the configured command itself failed.
type GateRunPlan struct {
	ResolveHead   bool
	LoadBlob      bool
	CheckDirty    bool
	ResolveWorker bool
	CreateLog     bool
	Run           bool
	Command       []string
	RecheckDirty  bool
	RecheckHead   bool
	ReadLog       bool
	Record        bool
	Evidence      GateEvidence
	Stdout        string
	Stderr        string
	Err           error
	SkipFailure   bool
}

// PlanGateRun decides the next arm gate run effect from facts the shell has loaded.
func PlanGateRun(f GateRunFacts) GateRunPlan {
	if plan, stop := planGateReady(f); stop {
		return plan
	}
	if plan, stop := planGateObserve(f); stop {
		return plan
	}
	return planGateFinish(f)
}

func planGateReady(f GateRunFacts) (GateRunPlan, bool) {
	if !profileValid(f.Profile) {
		return GateRunPlan{Err: invalidProfile(f.Profile)}, true
	}
	if !f.HeadResolved {
		return GateRunPlan{ResolveHead: true}, true
	}
	if !f.LoadAttempted {
		return GateRunPlan{LoadBlob: true}, true
	}
	if plan, stop := planProfile(f); stop {
		return plan, true
	}
	if !f.DirtyChecked {
		return GateRunPlan{CheckDirty: true}, true
	}
	if !f.WorkerResolved {
		return GateRunPlan{ResolveWorker: true}, true
	}
	if !f.LogCreated {
		return GateRunPlan{CreateLog: true}, true
	}
	if !f.Ran {
		return GateRunPlan{Run: true, Command: append([]string(nil), f.Profiles[f.Profile]...)}, true
	}
	return GateRunPlan{}, false
}

func planProfile(f GateRunFacts) (GateRunPlan, bool) {
	if f.LoadErr != nil {
		return GateRunPlan{Err: fmt.Errorf("load %s at HEAD: %w", f.GatesFile, f.LoadErr)}, true
	}
	command, ok := f.Profiles[f.Profile]
	if !ok {
		if len(f.Profiles) == 0 {
			return GateRunPlan{Err: noGates()}, true
		}
		return GateRunPlan{Err: fmt.Errorf("gate profile %q is not configured", f.Profile)}, true
	}
	if len(command) == 0 {
		return GateRunPlan{Err: fmt.Errorf("gate profile %q has an empty command", f.Profile)}, true
	}
	return GateRunPlan{}, false
}

func planGateObserve(f GateRunFacts) (GateRunPlan, bool) {
	if !f.DirtyRechecked {
		return GateRunPlan{RecheckDirty: true}, true
	}
	if !f.HeadRechecked {
		return GateRunPlan{RecheckHead: true}, true
	}
	if !f.LogRead {
		return GateRunPlan{ReadLog: true}, true
	}
	if !f.Recorded {
		return GateRunPlan{Record: true, Evidence: gateEvidence(f)}, true
	}
	return GateRunPlan{}, false
}

func planGateFinish(f GateRunFacts) GateRunPlan {
	exit := gateExitCode(f.RunErr)
	plan := GateRunPlan{
		Stdout: fmt.Sprintf("gate %s exit=%d log=%s\n", f.Profile, exit, f.LogFilePath),
	}
	if gateUncommitted(f) {
		plan.Stderr = "warning: dirty tree — gate evidence recorded as uncommitted (not citable)\n"
	}
	if f.RunErr != nil {
		plan.Err = fmt.Errorf("gate %s exited %d: %w", f.Profile, exit, f.RunErr)
		plan.SkipFailure = true
	}
	return plan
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

func gateUncommitted(f GateRunFacts) bool {
	return f.BeforeDirty || f.AfterDirty || f.AfterHEAD != f.HeadSHA
}

// gateExitCode reads an exit status from the error the shell observed.
// exec.ExitError implements this method. Any other failure is exit 1.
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

func gateEvidence(f GateRunFacts) GateEvidence {
	head, tail := gateOutputExcerpt(f.LogBytes)
	sum := sha256.Sum256(f.LogBytes)
	ci, runID, repo := actionsCI(f.GitHubActions, f.ActionsRunID, f.ActionsRepository)
	return GateEvidence{
		Profile:           f.Profile,
		Command:           append([]string(nil), f.Profiles[f.Profile]...),
		HeadSHA:           f.HeadSHA,
		Start:             f.Start,
		End:               f.End,
		Exit:              gateExitCode(f.RunErr),
		Uncommitted:       gateUncommitted(f),
		CI:                ci,
		ActionsRunID:      runID,
		ActionsRepository: repo,
		OutputHash:        hex.EncodeToString(sum[:]),
		OutputHead:        head,
		OutputTail:        tail,
		LogPath:           f.AbsLog,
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
