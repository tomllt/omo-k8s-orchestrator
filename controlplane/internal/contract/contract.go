// Package contract freezes the v1.0 platform vocabulary signed off in M0.
//
// It is the single source for the Go control plane; the TypeScript console
// types are generated from this package by cmd/contractgen. Field names,
// event names, status values and error codes must not drift from the PRD and
// the M0 signoff record; TestContractFrozen re-derives the expectations from
// both documents.
package contract

import (
	"encoding/json"
	"fmt"
)

// EnvelopeVersion is the only accepted event envelope version.
const EnvelopeVersion = 1

// TaskStatus is the task state from PRD 9.1.
type TaskStatus string

// Task states. waiting_approval and expired are reserved for v1.1; v1.0 has
// no path that enters them, but the vocabulary is frozen. Concretely: neither
// appears as a target in store.signedTaskEdges, so every transition into them
// is rejected, and TransitionEventType keeps the expired mapping even though no
// edge reaches it (TestReservedStatusesAreUnreachable pins both halves).
const (
	TaskStatusNeedsClassification TaskStatus = "needs_classification"
	TaskStatusQueued              TaskStatus = "queued"
	TaskStatusStarting            TaskStatus = "starting"
	TaskStatusRunning             TaskStatus = "running"
	TaskStatusSucceeded           TaskStatus = "succeeded"
	TaskStatusFailed              TaskStatus = "failed"
	TaskStatusFailedVerification  TaskStatus = "failed_verification"
	TaskStatusWaitingApproval     TaskStatus = "waiting_approval"
	TaskStatusRejected            TaskStatus = "rejected"
	TaskStatusExpired             TaskStatus = "expired"
	TaskStatusFailedStart         TaskStatus = "failed_start"
	TaskStatusCancelled           TaskStatus = "cancelled"
	TaskStatusCancelRequested     TaskStatus = "cancel_requested"
)

// TaskStatuses lists every task state in PRD 9.1.
var TaskStatuses = []TaskStatus{
	TaskStatusNeedsClassification,
	TaskStatusQueued,
	TaskStatusStarting,
	TaskStatusRunning,
	TaskStatusSucceeded,
	TaskStatusFailed,
	TaskStatusFailedVerification,
	TaskStatusWaitingApproval,
	TaskStatusRejected,
	TaskStatusExpired,
	TaskStatusFailedStart,
	TaskStatusCancelled,
	TaskStatusCancelRequested,
}

// TerminalTaskStatuses lists the terminal states from PRD 9.1 rule 1.
var TerminalTaskStatuses = []TaskStatus{
	TaskStatusSucceeded,
	TaskStatusFailed,
	TaskStatusFailedVerification,
	TaskStatusCancelled,
	TaskStatusRejected,
	TaskStatusExpired,
	TaskStatusFailedStart,
}

// AttemptStatus is the attempt state from PRD 9.2.
type AttemptStatus string

// Attempt states.
const (
	AttemptStatusPlanned      AttemptStatus = "planned"
	AttemptStatusLaunching    AttemptStatus = "launching"
	AttemptStatusBound        AttemptStatus = "bound"
	AttemptStatusActive       AttemptStatus = "active"
	AttemptStatusCompleted    AttemptStatus = "completed"
	AttemptStatusFailed       AttemptStatus = "failed"
	AttemptStatusAborted      AttemptStatus = "aborted"
	AttemptStatusLost         AttemptStatus = "lost"
	AttemptStatusAbandoned    AttemptStatus = "abandoned"
	AttemptStatusLaunchFailed AttemptStatus = "launch_failed"
	AttemptStatusSuperseded   AttemptStatus = "superseded"
)

// AttemptStatuses lists every attempt state in PRD 9.2.
var AttemptStatuses = []AttemptStatus{
	AttemptStatusPlanned,
	AttemptStatusLaunching,
	AttemptStatusBound,
	AttemptStatusActive,
	AttemptStatusCompleted,
	AttemptStatusFailed,
	AttemptStatusAborted,
	AttemptStatusLost,
	AttemptStatusAbandoned,
	AttemptStatusLaunchFailed,
	AttemptStatusSuperseded,
}

// CommandStatus is the command receipt state from PRD 9.3. M0 signs off six
// states: the PRD "five" wording is a counting typo, the listed transitions
// and command events agree on recorded/accepted/applied/completed/unknown/
// rejected.
type CommandStatus string

// Command receipt states.
const (
	CommandStatusRecorded  CommandStatus = "recorded"
	CommandStatusAccepted  CommandStatus = "accepted"
	CommandStatusApplied   CommandStatus = "applied"
	CommandStatusCompleted CommandStatus = "completed"
	CommandStatusUnknown   CommandStatus = "unknown"
	CommandStatusRejected  CommandStatus = "rejected"
)

// CommandStatuses lists every command receipt state in PRD 9.3.
var CommandStatuses = []CommandStatus{
	CommandStatusRecorded,
	CommandStatusAccepted,
	CommandStatusApplied,
	CommandStatusCompleted,
	CommandStatusUnknown,
	CommandStatusRejected,
}

// EventType is the frozen event vocabulary from PRD 12.2 and M0 section 5.
// Heartbeats are SSE comments and are deliberately not events.
type EventType string

// Task lifecycle events, one per PRD 9.1 state boundary.
const (
	EventTaskQueued               EventType = "task_queued"
	EventTaskStarted              EventType = "task_started"
	EventTaskSucceeded            EventType = "task_succeeded"
	EventTaskFailed               EventType = "task_failed"
	EventTaskFailedVerification   EventType = "task_failed_verification"
	EventTaskFailedStart          EventType = "task_failed_start"
	EventTaskCancelled            EventType = "task_cancelled"
	EventTaskRejected             EventType = "task_rejected"
	EventTaskExpired              EventType = "task_expired"
	EventTaskClassificationNeeded EventType = "task_classification_required"
)

// Attempt events.
const (
	EventAttemptLaunching    EventType = "attempt_launching"
	EventAttemptBound        EventType = "attempt_bound"
	EventAttemptCompleted    EventType = "attempt_completed"
	EventAttemptFailed       EventType = "attempt_failed"
	EventAttemptAborted      EventType = "attempt_aborted"
	EventAttemptLost         EventType = "attempt_lost"
	EventAttemptAbandoned    EventType = "attempt_abandoned"
	EventAttemptLaunchFailed EventType = "attempt_launch_failed"
	EventAttemptSuperseded   EventType = "attempt_superseded"
)

// Step events.
const (
	EventStepStarted  EventType = "step_started"
	EventStepFinished EventType = "step_finished"
	EventStepFailed   EventType = "step_failed"
)

// Public summary events. progress_note without payload.transition is a plain
// summary; with payload.transition it carries a task state migration.
const (
	EventPlanReady    EventType = "plan_ready"
	EventProgressNote EventType = "progress_note"
)

// Tool events.
const (
	EventToolStarted  EventType = "tool_started"
	EventToolFinished EventType = "tool_finished"
	EventToolFailed   EventType = "tool_failed"
)

// Command events, one per PRD 9.3 receipt state.
const (
	EventCommandRecorded  EventType = "command_recorded"
	EventCommandAccepted  EventType = "command_accepted"
	EventCommandApplied   EventType = "command_applied"
	EventCommandCompleted EventType = "command_completed"
	EventCommandRejected  EventType = "command_rejected"
	EventCommandUnknown   EventType = "command_unknown"
)

// Approval events, reserved for v1.1.
const (
	EventApprovalRequested EventType = "approval_requested"
	EventApprovalResolved  EventType = "approval_resolved"
	EventApprovalExpired   EventType = "approval_expired"
)

// Gap and system events.
const (
	EventSourceGap      EventType = "source_gap"
	EventRetentionReset EventType = "retention_reset"
)

// Artifact events.
const (
	EventArtifactReady        EventType = "artifact_ready"
	EventVerificationFinished EventType = "verification_finished"
)

// Review event.
const EventReviewRecorded EventType = "review_recorded"

// EventTypes lists the complete frozen event vocabulary in PRD 12.2 order.
var EventTypes = []EventType{
	EventTaskQueued,
	EventTaskStarted,
	EventTaskSucceeded,
	EventTaskFailed,
	EventTaskFailedVerification,
	EventTaskFailedStart,
	EventTaskCancelled,
	EventTaskRejected,
	EventTaskExpired,
	EventTaskClassificationNeeded,

	EventAttemptLaunching,
	EventAttemptBound,
	EventAttemptCompleted,
	EventAttemptFailed,
	EventAttemptAborted,
	EventAttemptLost,
	EventAttemptAbandoned,
	EventAttemptLaunchFailed,
	EventAttemptSuperseded,

	EventStepStarted,
	EventStepFinished,
	EventStepFailed,

	EventPlanReady,
	EventProgressNote,

	EventToolStarted,
	EventToolFinished,
	EventToolFailed,

	EventCommandRecorded,
	EventCommandAccepted,
	EventCommandApplied,
	EventCommandCompleted,
	EventCommandRejected,
	EventCommandUnknown,

	EventApprovalRequested,
	EventApprovalResolved,
	EventApprovalExpired,

	EventSourceGap,
	EventRetentionReset,

	EventArtifactReady,
	EventVerificationFinished,

	EventReviewRecorded,
}

// TransitionEventTypes are the event types allowed to carry
// payload.transition. attempt_bound and plain summaries never move task state
// or bump taskVersion.
var TransitionEventTypes = []EventType{
	EventTaskQueued,
	EventTaskClassificationNeeded,
	EventProgressNote,
	EventTaskStarted,
	EventTaskSucceeded,
	EventTaskFailed,
	EventTaskFailedVerification,
	EventTaskFailedStart,
	EventTaskCancelled,
	EventTaskRejected,
	EventTaskExpired,
}

var (
	taskStatusSet     = makeSet(TaskStatuses)
	attemptStatusSet  = makeSet(AttemptStatuses)
	commandStatusSet  = makeSet(CommandStatuses)
	eventTypeSet      = makeSet(EventTypes)
	transitionTypeSet = makeSet(TransitionEventTypes)
	terminalStatusSet = makeSet(TerminalTaskStatuses)
)

func makeSet[T ~string](values []T) map[T]struct{} {
	set := make(map[T]struct{}, len(values))
	for _, v := range values {
		set[v] = struct{}{}
	}
	return set
}

// Valid reports whether s is a frozen task state.
func (s TaskStatus) Valid() bool { _, ok := taskStatusSet[s]; return ok }

// Terminal reports whether s is a terminal task state.
func (s TaskStatus) Terminal() bool { _, ok := terminalStatusSet[s]; return ok }

// Valid reports whether s is a frozen attempt state.
func (s AttemptStatus) Valid() bool { _, ok := attemptStatusSet[s]; return ok }

// Valid reports whether s is a frozen command receipt state.
func (s CommandStatus) Valid() bool { _, ok := commandStatusSet[s]; return ok }

// Valid reports whether t is a frozen event type.
func (t EventType) Valid() bool { _, ok := eventTypeSet[t]; return ok }

// TaskEvent is the PRD 12.1 envelope. attemptId is required and nullable;
// step, turnId and toolCallId are optional. Heartbeats are not events.
type TaskEvent struct {
	V          int            `json:"v"`
	TaskID     string         `json:"taskId"`
	AttemptID  *string        `json:"attemptId"`
	Cursor     int64          `json:"cursor"`
	Type       EventType      `json:"type"`
	At         string         `json:"at"`
	Step       string         `json:"step,omitempty"`
	TurnID     string         `json:"turnId,omitempty"`
	ToolCallID string         `json:"toolCallId,omitempty"`
	Payload    map[string]any `json:"payload"`
}

// EnvelopeFields records the PRD 12.1 field classes.
type EnvelopeFields struct {
	Version  int      `json:"version"`
	Required []string `json:"required"`
	Optional []string `json:"optional"`
	Nullable []string `json:"nullable"`
}

type envelopeField struct {
	Name     string
	Type     string
	Optional bool
	Nullable bool
}

// envelopeFieldSpecs drives both the Go envelope and the generated TypeScript
// interface. TestContractFrozen cross-checks it against the PRD block and the
// Go struct tags.
var envelopeFieldSpecs = []envelopeField{
	{Name: "v", Type: "1"},
	{Name: "taskId", Type: "string"},
	{Name: "attemptId", Type: "string | null", Nullable: true},
	{Name: "cursor", Type: "number"},
	{Name: "type", Type: "TaskEventType"},
	{Name: "at", Type: "string"},
	{Name: "step", Type: "string", Optional: true},
	{Name: "turnId", Type: "string", Optional: true},
	{Name: "toolCallId", Type: "string", Optional: true},
	{Name: "payload", Type: "Record<string, unknown>"},
}

// Envelope is the frozen required/optional/nullable envelope field map.
var Envelope = envelopeFromSpecs()

func envelopeFromSpecs() EnvelopeFields {
	fields := EnvelopeFields{Version: EnvelopeVersion}
	for _, f := range envelopeFieldSpecs {
		switch {
		case f.Optional:
			fields.Optional = append(fields.Optional, f.Name)
		default:
			fields.Required = append(fields.Required, f.Name)
		}
		if f.Nullable {
			fields.Nullable = append(fields.Nullable, f.Name)
		}
	}
	return fields
}

// TransitionPayload is payload.transition on a task state migration.
type TransitionPayload struct {
	From        *TaskStatus `json:"from"`
	To          TaskStatus  `json:"to"`
	TaskVersion int64       `json:"taskVersion"`
}

// TransitionOf extracts and validates payload.transition. A missing or
// malformed marker is not a transition.
func TransitionOf(event TaskEvent) (*TransitionPayload, bool) {
	raw, ok := event.Payload["transition"]
	if !ok {
		return nil, false
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return nil, false
	}
	for _, required := range []string{"from", "to", "taskVersion"} {
		if _, ok := fields[required]; !ok {
			return nil, false
		}
	}
	var transition TransitionPayload
	if err := json.Unmarshal(encoded, &transition); err != nil {
		return nil, false
	}
	if !transition.To.Valid() {
		return nil, false
	}
	if transition.From != nil && !transition.From.Valid() {
		return nil, false
	}
	if transition.TaskVersion < 1 {
		return nil, false
	}
	return &transition, true
}

// IsTransitionEvent reports whether the event is an allowed event type carrying
// a valid payload.transition marker.
func IsTransitionEvent(event TaskEvent) bool {
	if _, ok := transitionTypeSet[event.Type]; !ok {
		return false
	}
	_, ok := TransitionOf(event)
	return ok
}

// IsPlainProgressNote reports whether the event is a progress_note summary
// with no payload.transition key at all. A present but malformed marker is
// neither a transition nor a plain summary: retention must not prune it and
// storage validation rejects it.
func IsPlainProgressNote(event TaskEvent) bool {
	if event.Type != EventProgressNote {
		return false
	}
	_, present := event.Payload["transition"]
	return !present
}

// ValidateTransitionMarker rejects a payload.transition that is present but
// malformed. Absent markers are valid (plain summaries).
func ValidateTransitionMarker(event TaskEvent) error {
	if _, present := event.Payload["transition"]; !present {
		return nil
	}
	if _, ok := TransitionOf(event); !ok {
		return fmt.Errorf("contract: %s event %d has a malformed payload.transition", event.Type, event.Cursor)
	}
	return nil
}

// ErrorCode is the union of PRD 11.6 and the M0 supplemental codes.
type ErrorCode string

// PRD 11.6 base error codes.
const (
	CodeProjectNotAllowed       ErrorCode = "project_not_allowed"
	CodeProjectSuspended        ErrorCode = "project_suspended"
	CodeForbidden               ErrorCode = "forbidden"
	CodeIdempotencyConflict     ErrorCode = "idempotency_conflict"
	CodeCommandConflict         ErrorCode = "command_conflict"
	CodeTaskTerminal            ErrorCode = "task_terminal"
	CodeTaskNotClassified       ErrorCode = "task_not_classified"
	CodeProjectLimitReached     ErrorCode = "project_limit_reached"
	CodeExceedsTemplateLimit    ErrorCode = "exceeds_template_limit"
	CodeInvalidSecurityOverride ErrorCode = "invalid_security_override"
	CodeMissingImpactList       ErrorCode = "missing_impact_list"
	CodeArtifactExpired         ErrorCode = "artifact_expired"
	CodeRateLimited             ErrorCode = "rate_limited"
)

// M0 supplemental error codes.
const (
	CodeMissingIdempotencyKey ErrorCode = "missing_idempotency_key"
	CodeUnauthenticated       ErrorCode = "unauthenticated"
	CodeInvalidInitialOwner   ErrorCode = "invalid_initial_owner"
	CodeInvalidBaseCommit     ErrorCode = "invalid_base_commit"
	CodeVersionConflict       ErrorCode = "version_conflict"
	CodeStateConflict         ErrorCode = "state_conflict"
	CodeInvalidRequest        ErrorCode = "invalid_request"
	CodeNotFound              ErrorCode = "not_found"
	CodeMethodNotAllowed      ErrorCode = "method_not_allowed"
)

// ApiError is the error object from PRD 11.1.
type ApiError struct {
	Code      ErrorCode      `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details"`
	RequestID string         `json:"requestId"`
}

// ApiErrorBody is the complete error response body.
type ApiErrorBody struct {
	Error ApiError `json:"error"`
}

// ErrorDefinition binds a code to its HTTP status and, where M0 froze one, the
// exact response sample.
type ErrorDefinition struct {
	Code   ErrorCode     `json:"code"`
	HTTP   int           `json:"http"`
	Sample *ApiErrorBody `json:"sample"`
}

func sample(code ErrorCode, message string, details map[string]any, requestID string) *ApiErrorBody {
	if details == nil {
		details = map[string]any{}
	}
	return &ApiErrorBody{Error: ApiError{
		Code:      code,
		Message:   message,
		Details:   details,
		RequestID: requestID,
	}}
}

// ErrorDefinitions is the frozen error set in PRD order followed by M0 order.
var ErrorDefinitions = []ErrorDefinition{
	{Code: CodeProjectNotAllowed, HTTP: 403},
	{Code: CodeProjectSuspended, HTTP: 403},
	{Code: CodeForbidden, HTTP: 403},
	{Code: CodeIdempotencyConflict, HTTP: 409},
	{Code: CodeCommandConflict, HTTP: 409},
	{Code: CodeTaskTerminal, HTTP: 409},
	{Code: CodeTaskNotClassified, HTTP: 409},
	{Code: CodeProjectLimitReached, HTTP: 422},
	{Code: CodeExceedsTemplateLimit, HTTP: 422},
	{Code: CodeInvalidSecurityOverride, HTTP: 422},
	{Code: CodeMissingImpactList, HTTP: 422},
	{Code: CodeArtifactExpired, HTTP: 410},
	{Code: CodeRateLimited, HTTP: 429},

	{Code: CodeMissingIdempotencyKey, HTTP: 400, Sample: sample(CodeMissingIdempotencyKey, "Idempotency key required", nil, "r1")},
	{Code: CodeUnauthenticated, HTTP: 401, Sample: sample(CodeUnauthenticated, "Authentication required", nil, "r2")},
	{Code: CodeInvalidInitialOwner, HTTP: 422, Sample: sample(CodeInvalidInitialOwner, "Invalid initial owner", nil, "r3")},
	{Code: CodeInvalidBaseCommit, HTTP: 422, Sample: sample(CodeInvalidBaseCommit, "Invalid base commit", nil, "r4")},
	{Code: CodeVersionConflict, HTTP: 409, Sample: sample(CodeVersionConflict, "Version changed", map[string]any{"currentVersion": 3}, "r5")},
	{Code: CodeStateConflict, HTTP: 409, Sample: sample(CodeStateConflict, "Action conflicts with current state", nil, "r6")},
	{Code: CodeInvalidRequest, HTTP: 422, Sample: sample(CodeInvalidRequest, "Invalid request", nil, "r7")},
	{Code: CodeNotFound, HTTP: 404, Sample: sample(CodeNotFound, "Resource not found", nil, "r8")},
	{Code: CodeMethodNotAllowed, HTTP: 405, Sample: sample(CodeMethodNotAllowed, "Method not allowed", nil, "r9")},
}

// ErrorDefinitionFor returns the frozen definition for code.
func ErrorDefinitionFor(code ErrorCode) (ErrorDefinition, bool) {
	for _, def := range ErrorDefinitions {
		if def.Code == code {
			return def, true
		}
	}
	return ErrorDefinition{}, false
}

// TransitionSamples returns the M0 section 5 transition sample pair: a marked
// progress_note entering starting and task_started entering running.
func TransitionSamples() []TaskEvent {
	attemptID := "a1"
	fromQueued := TaskStatusQueued
	fromStarting := TaskStatusStarting
	return []TaskEvent{
		{
			V:         EnvelopeVersion,
			TaskID:    "t1",
			AttemptID: &attemptID,
			Cursor:    3,
			Type:      EventProgressNote,
			At:        "2026-12-05T10:00:01Z",
			Payload: map[string]any{
				"transition": TransitionPayload{From: &fromQueued, To: TaskStatusStarting, TaskVersion: 2},
			},
		},
		{
			V:         EnvelopeVersion,
			TaskID:    "t1",
			AttemptID: &attemptID,
			Cursor:    4,
			Type:      EventTaskStarted,
			At:        "2026-12-05T10:00:02Z",
			Payload: map[string]any{
				"transition": TransitionPayload{From: &fromStarting, To: TaskStatusRunning, TaskVersion: 3},
			},
		},
	}
}

// ValidateEvent checks the envelope invariants that do not depend on storage.
func ValidateEvent(event TaskEvent) error {
	if event.V != EnvelopeVersion {
		return fmt.Errorf("contract: envelope v must be %d, got %d", EnvelopeVersion, event.V)
	}
	if event.TaskID == "" {
		return fmt.Errorf("contract: taskId is required")
	}
	if event.Cursor < 1 {
		return fmt.Errorf("contract: cursor must be positive")
	}
	if !event.Type.Valid() {
		return fmt.Errorf("contract: unknown event type %q", event.Type)
	}
	if event.At == "" {
		return fmt.Errorf("contract: at is required")
	}
	if event.Payload == nil {
		return fmt.Errorf("contract: payload is required")
	}
	return nil
}
