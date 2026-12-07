package contract

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const repoRoot = "../../.."

func readDoc(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// Pin the reviewed module after CRLF normalization. A generator run or a
// snapshot refresh cannot change the module this test accepts.
const (
	goldenModulePath   = "testdata/contract.ts.golden"
	goldenModuleSHA256 = "1e213cd006e8952acb33da611856090a7ee30cdb968b0dba87b9d2d3ba7c4cb5"
)

func readGoldenModule(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(goldenModulePath)
	if err != nil {
		t.Fatalf("read reviewed golden module %s: %v", goldenModulePath, err)
	}
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	sum := sha256.Sum256([]byte(normalized))
	if got := hex.EncodeToString(sum[:]); got != goldenModuleSHA256 {
		t.Fatalf("reviewed golden module %s has normalized SHA-256 %s, want pinned %s", goldenModulePath, got, goldenModuleSHA256)
	}
	return normalized
}

func docSection(t *testing.T, text, start, end string) string {
	t.Helper()
	first := strings.Index(text, start)
	if first < 0 {
		t.Fatalf("missing section start %q", start)
	}
	last := strings.Index(text[first+len(start):], end)
	if last < 0 {
		t.Fatalf("missing section end %q after %q", end, start)
	}
	return text[first+len(start) : first+len(start)+last]
}

func docRows(text string) [][]string {
	var rows [][]string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(line, "|")[1 : len(strings.Split(line, "|"))-1]
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	return rows
}

var (
	fencePattern = regexp.MustCompile("(?s)```[a-z]*\\n?(.*?)```")
	tokenPattern = regexp.MustCompile(`[a-z][a-z_]*`)
	arrowPattern = regexp.MustCompile(`►\s*([a-z][a-z_]*)`)
	codePattern  = regexp.MustCompile("^`([a-z_]+)`$")
	httpPattern  = regexp.MustCompile(`^\d{3}$`)
)

func codeFence(t *testing.T, text string) string {
	t.Helper()
	match := fencePattern.FindStringSubmatch(text)
	if match == nil {
		t.Fatalf("no code fence in %q", text)
	}
	return match[1]
}

// jsonFenceAfter returns the first ```json block starting at anchor.
func jsonFenceAfter(t *testing.T, text, anchor string) string {
	t.Helper()
	start := strings.Index(text, anchor)
	if start < 0 {
		t.Fatalf("missing anchor %q", anchor)
	}
	rest := text[start+len(anchor):]
	end := strings.Index(rest, "```")
	if end < 0 {
		t.Fatalf("unterminated json fence after %q", anchor)
	}
	return rest[:end]
}

// arrowStates extracts the states of a PRD state-graph fence: the entry token
// plus every token following a transition arrow.
func arrowStates(fence string) []string {
	states := []string{}
	for _, match := range arrowPattern.FindAllStringSubmatch(fence, -1) {
		states = append(states, match[1])
	}
	entry := tokenPattern.FindString(fence)
	if entry != "" {
		states = append([]string{entry}, states...)
	}
	return states
}

func tokens(text string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, token := range tokenPattern.FindAllString(text, -1) {
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	sort.Strings(out)
	return out
}

func backticked(cell string) []string {
	var out []string
	for _, match := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(cell, -1) {
		out = append(out, match[1])
	}
	return out
}

func sortedSet(values []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, v := range values {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func assertSet(t *testing.T, label string, actual, expected []string) {
	t.Helper()
	got, want := sortedSet(actual), sortedSet(expected)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s mismatch\n got: %v\nwant: %v", label, got, want)
	}
	if len(actual) != len(got) {
		t.Fatalf("%s contains duplicates: %v", label, actual)
	}
}

// signedError is one signed error code with its signed HTTP status.
type signedError struct {
	code   string
	status string
}

// signedErrorOrder re-derives the signed error inventory in PRD 11.6 order
// followed by M0 supplemental order. It is the oracle for the Go and
// TypeScript inventories and, because order is preserved, also for the exact
// generated declaration text.
func signedErrorOrder(t *testing.T, prd, signoff string) []signedError {
	t.Helper()
	var ordered []signedError
	seen := map[string]string{}
	add := func(code, status, source string) {
		if previous, ok := seen[code]; ok {
			t.Fatalf("error code %q signed twice (%s and %s)", code, previous, source)
		}
		seen[code] = source
		ordered = append(ordered, signedError{code: code, status: status})
	}
	for _, row := range docRows(docSection(t, prd, "### 11.6 错误码", "## 12. 事件模型")) {
		if len(row) < 2 || !httpPattern.MatchString(row[1]) {
			continue
		}
		if match := codePattern.FindStringSubmatch(row[0]); match != nil {
			add(match[1], row[1], "PRD 11.6")
		}
	}
	for _, row := range docRows(docSection(t, signoff, "| 补充代码 |", "**签收结论：**")) {
		if len(row) < 2 || !httpPattern.MatchString(row[1]) {
			continue
		}
		if match := codePattern.FindStringSubmatch(row[0]); match != nil {
			add(match[1], row[1], "M0 supplement")
		}
	}
	if len(ordered) != 22 {
		t.Fatalf("expected 22 signed error codes, got %d: %v", len(ordered), ordered)
	}
	return ordered
}

// signedErrorStatuses is the same oracle keyed by code, for inventory checks.
func signedErrorStatuses(t *testing.T, prd, signoff string) map[string]string {
	t.Helper()
	statuses := map[string]string{}
	for _, entry := range signedErrorOrder(t, prd, signoff) {
		statuses[entry.code] = entry.status
	}
	return statuses
}

// signedErrorDeclarations renders the exact TypeScript error union and HTTP
// map required by the signed PRD 11.6 and M0 rows. It reads only the signed
// oracle; it never reads generated output, the live module, or the golden
// fixture for its expectation.
func signedErrorDeclarations(ordered []signedError) (union, httpMap string) {
	var u, m strings.Builder
	u.WriteString("export type ApiErrorCode =")
	for _, entry := range ordered {
		fmt.Fprintf(&u, "\n  | %q", entry.code)
	}
	m.WriteString("export const API_ERROR_HTTP: Record<ApiErrorCode, number> = {")
	for _, entry := range ordered {
		fmt.Fprintf(&m, "\n  %q: %s,", entry.code, entry.status)
	}
	m.WriteString("\n}")
	return u.String(), m.String()
}

// assertDeclaration compares a complete emitted declaration with its canonical
// form and reports the first differing line.
func assertDeclaration(t *testing.T, label, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(gotLines) && i < len(wantLines); i++ {
		if gotLines[i] != wantLines[i] {
			t.Fatalf("%s drifted at line %d\n got: %q\nwant: %q", label, i+1, gotLines[i], wantLines[i])
		}
	}
	t.Fatalf("%s has %d lines, want %d\n got: %q\nwant: %q", label, len(gotLines), len(wantLines), got, want)
}

// wireObject marshals an envelope with the real encoder and returns its raw
// JSON members, so field presence is observed on the wire rather than inferred
// from struct metadata.
func wireObject(t *testing.T, event TaskEvent) map[string]json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	return raw
}

func statusStrings[T ~string](values []T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

// TestContractFrozen is the task-1 gate: it re-derives every frozen item from
// the PRD and the M0 signoff record instead of trusting contract.go, then
// checks both generated artifacts agree.
// envelopeClasses are the PRD 12.1 field classes, parsed from the PRD block.
type envelopeClasses struct {
	required []string
	optional []string
	nullable []string
}

func parsePRDEnvelope(t *testing.T, prd string) envelopeClasses {
	t.Helper()
	block := codeFence(t, docSection(t, prd, "### 12.1 信封", "### 12.2 事件类型"))
	var classes envelopeClasses
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "type TaskEvent") || line == "}" {
			continue
		}
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			t.Fatalf("unparseable envelope line %q", line)
		}
		name = strings.TrimSpace(name)
		if strings.HasSuffix(name, "?") {
			classes.optional = append(classes.optional, strings.TrimSuffix(name, "?"))
		} else {
			classes.required = append(classes.required, name)
		}
		typ := strings.TrimSpace(strings.SplitN(rest, "//", 2)[0])
		if strings.Contains(typ, "| null") {
			classes.nullable = append(classes.nullable, name)
		}
	}
	return classes
}

func TestContractFrozen(t *testing.T) {
	prd := readDoc(t, ".omo/prd/omo-orchestration-platform-prd.md")
	signoff := readDoc(t, ".omo/plans/m0-signoff.md")

	t.Run("task statuses match PRD 9.1", func(t *testing.T) {
		fence := codeFence(t, docSection(t, prd, "### 9.1 任务状态", "规则："))
		expected := tokens(fence)
		if len(expected) != 13 {
			t.Fatalf("PRD 9.1 parse expected 13 states, got %v", expected)
		}
		assertSet(t, "task statuses", statusStrings(TaskStatuses), expected)
		for _, status := range TaskStatuses {
			if !status.Valid() {
				t.Fatalf("%q not Valid()", status)
			}
		}
		if len(TerminalTaskStatuses) != 7 {
			t.Fatalf("expected 7 terminal states, got %d", len(TerminalTaskStatuses))
		}
		for _, terminal := range TerminalTaskStatuses {
			if !terminal.Terminal() {
				t.Fatalf("%q not Terminal()", terminal)
			}
		}
		if TaskStatusQueued.Terminal() || TaskStatusCancelRequested.Terminal() {
			t.Fatalf("non-terminal states marked terminal")
		}
	})

	t.Run("attempt statuses match PRD 9.2", func(t *testing.T) {
		fence := codeFence(t, docSection(t, prd, "### 9.2 尝试状态", "规则："))
		expected := arrowStates(fence)
		if len(expected) != 11 {
			t.Fatalf("PRD 9.2 parse expected 11 states, got %v", expected)
		}
		assertSet(t, "attempt statuses", statusStrings(AttemptStatuses), expected)
	})

	t.Run("command receipt states match PRD 9.3 and M0 six-state signoff", func(t *testing.T) {
		fence := codeFence(t, docSection(t, prd, "### 9.3 命令回执状态", "规则："))
		expected := arrowStates(fence)
		if len(expected) != 6 {
			t.Fatalf("PRD 9.3 parse expected 6 states, got %v", expected)
		}
		assertSet(t, "command statuses", statusStrings(CommandStatuses), expected)
		if !strings.Contains(signoff, "签收**六态**") {
			t.Fatalf("M0 six-state signoff sentence missing")
		}
	})

	t.Run("event vocabulary matches PRD 12.2 and M0 section 5", func(t *testing.T) {
		var prdEvents, signedEvents []string
		for _, row := range docRows(docSection(t, prd, "### 12.2 事件类型", "**心跳不是事件。**")) {
			if len(row) == 3 {
				prdEvents = append(prdEvents, backticked(row[1])...)
			}
		}
		for _, row := range docRows(docSection(t, signoff, "| 事件类别 |", "信封必填")) {
			if len(row) == 2 {
				signedEvents = append(signedEvents, backticked(row[1])...)
			}
		}
		assertSet(t, "PRD event vocabulary", prdEvents, signedEvents)
		if len(prdEvents) != 41 {
			t.Fatalf("expected 41 frozen events, got %d: %v", len(prdEvents), prdEvents)
		}
		assertSet(t, "Go event vocabulary", statusStrings(EventTypes), prdEvents)
		if EventType("heartbeat").Valid() {
			t.Fatalf("heartbeat must not be an event type")
		}
	})

	t.Run("envelope required optional nullable maps match PRD 12.1", func(t *testing.T) {
		classes := parsePRDEnvelope(t, prd)
		assertSet(t, "required envelope fields", Envelope.Required, classes.required)
		assertSet(t, "optional envelope fields", Envelope.Optional, classes.optional)
		assertSet(t, "nullable envelope fields", Envelope.Nullable, classes.nullable)
		if Envelope.Version != 1 {
			t.Fatalf("envelope version must be 1")
		}

		// The initial queued event has no attempt yet: the required attemptId
		// must still appear as an explicit JSON null, and unset optional fields
		// must be absent. This is checked on the real encoder output first, so a
		// wire regression fails even if the struct metadata looks correct.
		initial := TaskEvent{
			V:       EnvelopeVersion,
			TaskID:  "t1",
			Cursor:  1,
			Type:    EventTaskQueued,
			At:      "2026-12-05T10:00:00Z",
			Payload: map[string]any{"transition": TransitionPayload{To: TaskStatusQueued, TaskVersion: 1}},
		}
		if err := ValidateEvent(initial); err != nil {
			t.Fatalf("initial queued event invalid: %v", err)
		}
		raw := wireObject(t, initial)
		for _, name := range classes.required {
			value, ok := raw[name]
			if !ok {
				t.Fatalf("wire envelope omits required field %q; got keys %v", name, sortedKeys(raw))
			}
			if name == "attemptId" {
				if string(value) != "null" {
					t.Fatalf("wire attemptId must be explicit null when no attempt exists, got %s", value)
				}
			}
		}
		for _, name := range classes.optional {
			if _, ok := raw[name]; ok {
				t.Fatalf("wire envelope emits unset optional field %q", name)
			}
		}

		// The Go struct metadata must agree with the same field classes.
		typ := reflect.TypeOf(TaskEvent{})
		structNullable := map[string]bool{}
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			tag := field.Tag.Get("json")
			name, options, _ := strings.Cut(tag, ",")
			if name == "" || name == "-" {
				continue
			}
			if field.Type.Kind() == reflect.Pointer {
				structNullable[name] = true
			}
			if contains(Envelope.Required, name) && contains(strings.Split(options, ","), "omitempty") {
				t.Fatalf("required field %q must never be omitempty", name)
			}
		}
		if len(structNullable) != len(classes.nullable) {
			t.Fatalf("Go nullable fields %v != PRD %v", structNullable, classes.nullable)
		}
		for _, name := range classes.nullable {
			if !structNullable[name] {
				t.Fatalf("Go field %q must be a pointer to be nullable", name)
			}
		}

		// Populated optional fields must survive as strings, and the nullable
		// attemptId must carry the attempt identifier rather than null.
		attemptID := "a1"
		step, turnID, toolCallID := "verify", "3", "call-1"
		populated := TaskEvent{
			V:          EnvelopeVersion,
			TaskID:     "t1",
			AttemptID:  &attemptID,
			Cursor:     2,
			Type:       EventStepStarted,
			At:         "2026-12-05T10:00:01Z",
			Step:       step,
			TurnID:     turnID,
			ToolCallID: toolCallID,
			Payload:    map[string]any{},
		}
		if err := ValidateEvent(populated); err != nil {
			t.Fatalf("populated event invalid: %v", err)
		}
		raw = wireObject(t, populated)
		for _, name := range classes.optional {
			value, ok := raw[name]
			if !ok {
				t.Fatalf("wire envelope drops populated optional field %q", name)
			}
			var text string
			if err := json.Unmarshal(value, &text); err != nil {
				t.Fatalf("optional field %q must be a JSON string: %v", name, err)
			}
			if text == "" {
				t.Fatalf("optional field %q lost its value", name)
			}
		}
		if string(raw["attemptId"]) != `"a1"` {
			t.Fatalf("wire attemptId must carry the attempt id, got %s", raw["attemptId"])
		}
	})

	t.Run("error codes match PRD 11.6 plus M0 supplements", func(t *testing.T) {
		var base []string
		baseHTTP := map[string]string{}
		for _, row := range docRows(docSection(t, prd, "### 11.6 错误码", "## 12. 事件模型")) {
			if len(row) < 2 || !httpPattern.MatchString(row[1]) {
				continue
			}
			match := codePattern.FindStringSubmatch(row[0])
			if match == nil {
				continue
			}
			base = append(base, match[1])
			baseHTTP[match[1]] = row[1]
		}
		if len(base) != 13 {
			t.Fatalf("expected 13 PRD codes, got %v", base)
		}

		var signedBase []string
		for _, row := range docRows(docSection(t, signoff, "| 基集代码 |", "**M0 补充集合")) {
			if len(row) < 2 || !httpPattern.MatchString(row[1]) {
				continue
			}
			if match := codePattern.FindStringSubmatch(row[0]); match != nil {
				signedBase = append(signedBase, match[1])
			}
		}
		assertSet(t, "signed base codes", signedBase, base)

		type supplemental struct {
			code string
			http string
			body string
		}
		var extras []supplemental
		for _, row := range docRows(docSection(t, signoff, "| 补充代码 |", "**签收结论：**")) {
			if len(row) < 3 || !httpPattern.MatchString(row[1]) {
				continue
			}
			match := codePattern.FindStringSubmatch(row[0])
			if match == nil {
				continue
			}
			extras = append(extras, supplemental{code: match[1], http: row[1], body: strings.Trim(row[2], "`")})
		}
		if len(extras) != 9 {
			t.Fatalf("expected 9 M0 supplemental codes, got %d", len(extras))
		}

		var all []string
		all = append(all, base...)
		for _, extra := range extras {
			all = append(all, extra.code)
		}
		assertSet(t, "Go error codes", statusStrings(errorCodes()), all)
		if len(ErrorDefinitions) != len(all) {
			t.Fatalf("ErrorDefinitions has duplicates: %d vs %d", len(ErrorDefinitions), len(all))
		}

		for _, def := range ErrorDefinitions {
			if http, ok := baseHTTP[string(def.Code)]; ok {
				if itoa(def.HTTP) != http {
					t.Fatalf("%s HTTP %d != PRD %s", def.Code, def.HTTP, http)
				}
				if def.Sample != nil {
					t.Fatalf("%s must not invent a sample body", def.Code)
				}
			}
		}

		for _, extra := range extras {
			def, ok := ErrorDefinitionFor(ErrorCode(extra.code))
			if !ok {
				t.Fatalf("missing M0 supplemental code %q", extra.code)
			}
			if itoa(def.HTTP) != extra.http {
				t.Fatalf("%s HTTP %d != M0 %s", extra.code, def.HTTP, extra.http)
			}
			if def.Sample == nil {
				t.Fatalf("%s has no frozen response sample", extra.code)
			}
			var expected map[string]any
			if err := json.Unmarshal([]byte(extra.body), &expected); err != nil {
				t.Fatalf("parse M0 body for %s: %v", extra.code, err)
			}
			encoded, err := json.Marshal(def.Sample)
			if err != nil {
				t.Fatalf("marshal sample %s: %v", extra.code, err)
			}
			var actual map[string]any
			if err := json.Unmarshal(encoded, &actual); err != nil {
				t.Fatalf("unmarshal sample %s: %v", extra.code, err)
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("%s sample mismatch\n got: %s\nwant: %s", extra.code, encoded, extra.body)
			}
		}

		unauthorized, ok := ErrorDefinitionFor(CodeUnauthenticated)
		if !ok || unauthorized.HTTP != 401 || unauthorized.Sample == nil {
			t.Fatalf("401 unauthenticated sample missing")
		}
		if unauthorized.Sample.Error.Message != "Authentication required" || len(unauthorized.Sample.Error.Details) != 0 {
			t.Fatalf("401 sample body drifted: %+v", unauthorized.Sample.Error)
		}
		owner, ok := ErrorDefinitionFor(CodeInvalidInitialOwner)
		if !ok || owner.HTTP != 422 || owner.Sample == nil {
			t.Fatalf("422 invalid_initial_owner sample missing")
		}
		if owner.Sample.Error.Message != "Invalid initial owner" || len(owner.Sample.Error.Details) != 0 {
			t.Fatalf("422 invalid_initial_owner sample drifted: %+v", owner.Sample.Error)
		}
	})

	t.Run("M0 transition samples and plain progress notes are distinguished", func(t *testing.T) {
		var expected []map[string]any
		block := jsonFenceAfter(t, signoff, "```json")
		if err := json.Unmarshal([]byte(block), &expected); err != nil {
			t.Fatalf("parse M0 samples: %v", err)
		}
		if len(expected) != 2 {
			t.Fatalf("expected 2 M0 transition samples")
		}
		actual := TransitionSamples()
		if len(actual) != 2 {
			t.Fatalf("expected 2 Go transition samples")
		}
		for i, event := range actual {
			if err := ValidateEvent(event); err != nil {
				t.Fatalf("sample %d invalid: %v", i, err)
			}
			encoded, err := json.Marshal(event)
			if err != nil {
				t.Fatalf("marshal sample %d: %v", i, err)
			}
			var got map[string]any
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatalf("unmarshal sample %d: %v", i, err)
			}
			if !reflect.DeepEqual(got, expected[i]) {
				t.Fatalf("sample %d mismatch\n got: %s\nwant: %s", i, encoded, mustJSON(expected[i]))
			}
		}

		starting := actual[0]
		if starting.Type != EventProgressNote {
			t.Fatalf("queued->starting must use progress_note, got %s", starting.Type)
		}
		transition, ok := TransitionOf(starting)
		if !ok || transition.From == nil || *transition.From != TaskStatusQueued || transition.To != TaskStatusStarting || transition.TaskVersion != 2 {
			t.Fatalf("queued->starting transition drifted: %+v", transition)
		}
		if !IsTransitionEvent(starting) || IsPlainProgressNote(starting) {
			t.Fatalf("marked progress_note must count as a transition, not a plain summary")
		}

		running := actual[1]
		if running.Type != EventTaskStarted {
			t.Fatalf("starting->running must use task_started, got %s", running.Type)
		}
		transition, ok = TransitionOf(running)
		if !ok || transition.From == nil || *transition.From != TaskStatusStarting || transition.To != TaskStatusRunning || transition.TaskVersion != 3 {
			t.Fatalf("starting->running transition drifted: %+v", transition)
		}
		if starting.Cursor >= running.Cursor {
			t.Fatalf("transition cursors must increase")
		}

		plain := TaskEvent{V: 1, TaskID: "t1", Cursor: 9, Type: EventProgressNote, At: "2026-12-05T10:00:03Z", Payload: map[string]any{"message": "still working"}}
		if !IsPlainProgressNote(plain) || IsTransitionEvent(plain) {
			t.Fatalf("plain progress_note must not be treated as a transition")
		}
		if err := ValidateTransitionMarker(plain); err != nil {
			t.Fatalf("plain summary must pass marker validation: %v", err)
		}
		plain.Payload["transition"] = map[string]any{"from": "queued"}
		if IsTransitionEvent(plain) || IsPlainProgressNote(plain) {
			t.Fatalf("malformed transition marker must be neither transition nor plain summary")
		}
		if err := ValidateTransitionMarker(plain); err == nil {
			t.Fatalf("malformed transition marker must fail validation")
		}

		for _, eventType := range TransitionEventTypes {
			if !eventType.Valid() {
				t.Fatalf("transition event %q is not in the frozen vocabulary", eventType)
			}
		}
		if contains(statusStrings(TransitionEventTypes), string(EventAttemptBound)) {
			t.Fatalf("attempt_bound must never carry a task transition")
		}
	})

	t.Run("generated fixtures and TypeScript match the frozen contract", func(t *testing.T) {
		// Authenticate the baseline before comparing it to any live output.
		goldenTS := readGoldenModule(t)
		liveTS := readDoc(t, "console/src/lib/contract.ts")
		assertDeclaration(t, "contract.ts vs reviewed golden module", liveTS, goldenTS)

		// Check the signed rendering against the authenticated module. Byte
		// equality above already rejects any extra or altered TypeScript.
		ordered := signedErrorOrder(t, prd, signoff)
		wantUnion, wantHTTP := signedErrorDeclarations(ordered)
		const unionHeader = "export type ApiErrorCode ="
		got := docSection(t, goldenTS, "\n"+unionHeader, "\n\nexport interface ApiError {")
		assertDeclaration(t, "reviewed TypeScript error declarations vs signed inventory", unionHeader+got, wantUnion+"\n\n"+wantHTTP)

		problems, err := CheckGenerated(repoRoot)
		if err != nil {
			t.Fatalf("check generated: %v", err)
		}
		if len(problems) > 0 {
			t.Fatalf("generated artifacts are stale:\n%s", strings.Join(problems, "\n"))
		}

		files, err := GeneratedFiles()
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		again, err := GeneratedFiles()
		if err != nil {
			t.Fatalf("generate again: %v", err)
		}
		for path, content := range files {
			if !bytes.Equal(content, again[path]) {
				t.Fatalf("%s generation is not deterministic", path)
			}
		}

		var eventsDoc struct {
			EnvelopeVersion   int         `json:"envelopeVersion"`
			Events            []string    `json:"events"`
			TransitionEvents  []string    `json:"transitionEvents"`
			TransitionSamples []TaskEvent `json:"transitionSamples"`
		}
		if err := json.Unmarshal(files["controlplane/internal/contract/fixtures/events.json"], &eventsDoc); err != nil {
			t.Fatalf("parse events.json: %v", err)
		}
		if eventsDoc.EnvelopeVersion != 1 {
			t.Fatalf("events.json envelopeVersion %d", eventsDoc.EnvelopeVersion)
		}
		assertSet(t, "events.json vocabulary", eventsDoc.Events, statusStrings(EventTypes))
		assertSet(t, "events.json transition vocabulary", eventsDoc.TransitionEvents, statusStrings(TransitionEventTypes))
		if len(eventsDoc.TransitionSamples) != 2 {
			t.Fatalf("events.json must embed the two M0 transition samples")
		}

		var envelopeDoc struct {
			Version  int      `json:"version"`
			Required []string `json:"required"`
			Optional []string `json:"optional"`
			Nullable []string `json:"nullable"`
			Fields   []struct {
				Name     string `json:"name"`
				Type     string `json:"type"`
				Optional bool   `json:"optional"`
				Nullable bool   `json:"nullable"`
			} `json:"fields"`
		}
		if err := json.Unmarshal(files["controlplane/internal/contract/fixtures/envelope.json"], &envelopeDoc); err != nil {
			t.Fatalf("parse envelope.json: %v", err)
		}
		// The envelope fixture is checked against the PRD-derived classes, not
		// against the Go metadata it was rendered from.
		prdEnvelope := parsePRDEnvelope(t, prd)
		assertSet(t, "envelope.json required vs PRD", envelopeDoc.Required, prdEnvelope.required)
		assertSet(t, "envelope.json optional vs PRD", envelopeDoc.Optional, prdEnvelope.optional)
		assertSet(t, "envelope.json nullable vs PRD", envelopeDoc.Nullable, prdEnvelope.nullable)
		if len(envelopeDoc.Fields) != len(prdEnvelope.required)+len(prdEnvelope.optional) {
			t.Fatalf("envelope.json fields %d != PRD envelope classes", len(envelopeDoc.Fields))
		}

		var errorsDoc struct {
			Codes []struct {
				Code   string          `json:"code"`
				HTTP   int             `json:"http"`
				Sample json.RawMessage `json:"sample"`
			} `json:"codes"`
		}
		if err := json.Unmarshal(files["controlplane/internal/contract/fixtures/errors.json"], &errorsDoc); err != nil {
			t.Fatalf("parse errors.json: %v", err)
		}
		var fixtureCodes []string
		for _, entry := range errorsDoc.Codes {
			fixtureCodes = append(fixtureCodes, entry.Code)
		}
		var expectedEvents []string
		for _, row := range docRows(docSection(t, prd, "### 12.2 事件类型", "**心跳不是事件。**")) {
			if len(row) == 3 {
				expectedEvents = append(expectedEvents, backticked(row[1])...)
			}
		}

		// Independent expectation: the exact signed error union with statuses.
		signed := signedErrorStatuses(t, prd, signoff)
		var expectedCodes []string
		for code := range signed {
			expectedCodes = append(expectedCodes, code)
		}
		assertSet(t, "errors.json vocabulary vs signed union", fixtureCodes, expectedCodes)
		for _, entry := range errorsDoc.Codes {
			want, ok := signed[entry.Code]
			if !ok {
				t.Fatalf("errors.json has unsigned code %q", entry.Code)
			}
			if itoa(entry.HTTP) != want {
				t.Fatalf("errors.json %s HTTP %d != signed %s", entry.Code, entry.HTTP, want)
			}
		}

		// The emitted TS envelope must match the PRD classes as well.
		interfaceBlock := docSection(t, liveTS, "export interface TaskEvent {", "\n}")
		var tsRequired, tsOptional []string
		for _, line := range strings.Split(interfaceBlock, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || line == "export interface TaskEvent {" {
				continue
			}
			name, rest, ok := strings.Cut(line, ":")
			if !ok {
				t.Fatalf("unparseable TS envelope line %q", line)
			}
			name = strings.TrimSpace(name)
			if strings.HasSuffix(name, "?") {
				tsOptional = append(tsOptional, strings.TrimSuffix(name, "?"))
			} else {
				tsRequired = append(tsRequired, name)
			}
			if name == "attemptId" && strings.TrimSpace(strings.SplitN(rest, "//", 2)[0]) != "string | null" {
				t.Fatalf("contract.ts attemptId must be string | null, got %q", rest)
			}
		}
		assertSet(t, "contract.ts required fields vs PRD", tsRequired, prdEnvelope.required)
		assertSet(t, "contract.ts optional fields vs PRD", tsOptional, prdEnvelope.optional)

		for _, event := range expectedEvents {
			if !strings.Contains(liveTS, "\""+event+"\"") {
				t.Fatalf("contract.ts missing event %q", event)
			}
		}
		if !strings.Contains(liveTS, "export function isPlainProgressNote") || !strings.Contains(liveTS, "export function transitionOf") {
			t.Fatalf("contract.ts must expose the transition helpers")
		}
	})
}

// TestGeneratedCheckDetectsStaleArtifacts proves the generator guard fails on
// drifted output instead of reporting success.
func TestGeneratedCheckDetectsStaleArtifacts(t *testing.T) {
	root := t.TempDir()
	if err := WriteGenerated(root); err != nil {
		t.Fatalf("write generated: %v", err)
	}
	problems, err := CheckGenerated(root)
	if err != nil {
		t.Fatalf("check fresh: %v", err)
	}
	if len(problems) != 0 {
		t.Fatalf("fresh generation reported stale: %v", problems)
	}

	target := filepath.Join(root, "controlplane", "internal", "contract", "fixtures", "events.json")
	original, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read generated fixture: %v", err)
	}
	if err := os.WriteFile(target, bytes.Replace(original, []byte("\"task_queued\","), nil, 1), 0o644); err != nil {
		t.Fatalf("mutate fixture: %v", err)
	}
	problems, err = CheckGenerated(root)
	if err != nil {
		t.Fatalf("check stale: %v", err)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "events.json") || !strings.Contains(problems[0], "stale") {
		t.Fatalf("stale fixture not detected: %v", problems)
	}
}

// TestGeneratedWriteIsByteStable proves two independent runs emit identical
// bytes, so a rerun never produces a spurious diff.
func TestGeneratedWriteIsByteStable(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	if err := WriteGenerated(first); err != nil {
		t.Fatalf("write first: %v", err)
	}
	if err := WriteGenerated(second); err != nil {
		t.Fatalf("write second: %v", err)
	}
	for _, path := range GeneratedPaths() {
		a, err := os.ReadFile(filepath.Join(first, filepath.FromSlash(path)))
		if err != nil {
			t.Fatalf("read first %s: %v", path, err)
		}
		b, err := os.ReadFile(filepath.Join(second, filepath.FromSlash(path)))
		if err != nil {
			t.Fatalf("read second %s: %v", path, err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("%s differs between two clean generations", path)
		}
	}
}

// TestGeneratedCheckIgnoresCheckoutLineEndings proves the staleness guard does
// not fire on a CRLF checkout of unchanged LF artifacts.
func TestGeneratedCheckIgnoresCheckoutLineEndings(t *testing.T) {
	root := t.TempDir()
	if err := WriteGenerated(root); err != nil {
		t.Fatalf("write generated: %v", err)
	}
	for _, path := range GeneratedPaths() {
		abs := filepath.Join(root, filepath.FromSlash(path))
		content, err := os.ReadFile(abs)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		crlf := bytes.ReplaceAll(content, []byte("\n"), []byte("\r\n"))
		if err := os.WriteFile(abs, crlf, 0o644); err != nil {
			t.Fatalf("rewrite %s: %v", path, err)
		}
	}
	problems, err := CheckGenerated(root)
	if err != nil {
		t.Fatalf("check crlf: %v", err)
	}
	if len(problems) != 0 {
		t.Fatalf("CRLF checkout reported as stale: %v", problems)
	}
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func sortedKeys(values map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func errorCodes() []ErrorCode {
	out := make([]ErrorCode, len(ErrorDefinitions))
	for i, def := range ErrorDefinitions {
		out[i] = def.Code
	}
	return out
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var digits []byte
	for v > 0 {
		digits = append([]byte{byte('0' + v%10)}, digits...)
		v /= 10
	}
	return string(digits)
}

func mustJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err.Error()
	}
	return string(encoded)
}
