package mission

type MissionStatus string

type StepStatus string

const (
	StepPending      StepStatus = "pending"
	StepRunning      StepStatus = "running"
	StepPassed       StepStatus = "passed"
	StepFailed       StepStatus = "failed"
	StepNeedsChanges StepStatus = "needs_changes"
)

type AttemptStatus string

const (
	AttemptRunning     AttemptStatus = "running"
	AttemptReported    AttemptStatus = "reported"
	AttemptStopped     AttemptStatus = "stopped"
	AttemptSucceeded   AttemptStatus = "succeeded"
	AttemptFailed      AttemptStatus = "failed"
	AttemptReleased    AttemptStatus = "released"
	AttemptTakenOver   AttemptStatus = "taken_over"
	AttemptInterrupted AttemptStatus = "interrupted"
)

type CheckpointStatus string

const (
	CheckpointNotReached       CheckpointStatus = "not_reached"
	CheckpointPending          CheckpointStatus = "pending"
	CheckpointAccepted         CheckpointStatus = "accepted"
	CheckpointChangesRequested CheckpointStatus = "changes_requested"
	CheckpointInvalidated      CheckpointStatus = "invalidated"
)

type Verdict string

const (
	VerdictPassed       Verdict = "passed"
	VerdictFailed       Verdict = "failed"
	VerdictInconclusive Verdict = "inconclusive"
	VerdictNotRun       Verdict = "not_run"
)

type ProgressStatus string

const (
	ProgressWorking    ProgressStatus = "working"
	ProgressBlocked    ProgressStatus = "blocked"
	ProgressNeedsInput ProgressStatus = "needs-input"
	ProgressReady      ProgressStatus = "ready"
)

func (p ProgressStatus) Valid() bool {
	switch p {
	case ProgressWorking, ProgressBlocked, ProgressNeedsInput, ProgressReady:
		return true
	}
	return false
}

func (p ProgressStatus) Stuck() bool { return p == ProgressBlocked || p == ProgressNeedsInput }

type Ruling string

const (
	RulingAccept Ruling = "accept"
	RulingRevise Ruling = "revise"
)

func (m MissionStatus) Seated() bool {
	return m == StatusRunning || m == StatusWaiting || m == StatusParked || m == StatusMerging
}

func (m MissionStatus) AwaitsOutside() bool { return m == StatusParked || m == StatusMerging }

func (m MissionStatus) Finished() bool {
	return m == StatusSucceeded || m == StatusFailed || m == StatusCanceled
}

func (m MissionStatus) Underway() bool {
	return m == StatusRunning || m == StatusRetrying || m == StatusWaiting || m == StatusMerging
}

func (m MissionStatus) Completed() bool {
	return m == StatusSucceeded || m == StatusCanceled
}

func (a AttemptStatus) Active() bool {
	return a == AttemptRunning || a == AttemptReported || a == AttemptStopped
}

func (a AttemptStatus) Ended() bool { return a == AttemptSucceeded || a == AttemptFailed }
