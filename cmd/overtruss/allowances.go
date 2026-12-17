package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jrepp/overtruss/go/scan"
	"github.com/jrepp/overtruss/internal/engine"
)

const (
	exitAllowanceGrowth    = 1
	exitAllowanceApproval  = 2
	exitAllowanceInvalid   = 3
	allowanceArgumentCount = 2
	hexCharactersPerByte   = 2
)

type allowanceComparison struct {
	Base               string         `json:"base"`
	Candidate          string         `json:"candidate"`
	RatchetGrowth      []ratchetDelta `json:"ratchet_growth"`
	RatchetReductions  []ratchetDelta `json:"ratchet_reductions"`
	PolicyStrengthened []policyChange `json:"policy_strengthened"`
	ApprovalRequired   []policyChange `json:"approval_required"`
}

type ratchetDelta struct {
	Code              engine.Code      `json:"code"`
	BaseBaseline      string           `json:"base_baseline"`
	CandidateBaseline string           `json:"candidate_baseline"`
	Added             []baselineCount  `json:"added,omitempty"`
	Increased         []baselineChange `json:"increased,omitempty"`
	Removed           []baselineCount  `json:"removed,omitempty"`
	Decreased         []baselineChange `json:"decreased,omitempty"`
}

type baselineCount struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

type baselineChange struct {
	Key  string `json:"key"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

type policyChange struct {
	Code   engine.Code    `json:"code"`
	Reason string         `json:"reason"`
	Points []engine.Point `json:"points,omitempty"`
}

type revisionSnapshot struct {
	trusses   map[engine.Code]engine.Truss
	baselines map[engine.Code]revisionBaseline
}

type revisionBaseline struct {
	path   string
	counts engine.Baseline
}

// allowancesCmd compares policy and ratchet allowance data from two local
// commits. It reads Git blobs only; it never checks out or runs candidate code.
func allowancesCmd(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	if len(args) != allowanceArgumentCount {
		say(stderr, "usage: overtruss allowances BASE_COMMIT CANDIDATE_COMMIT\n")
		return exitAllowanceInvalid
	}
	repo, err := gitRoot(ctx)
	if err != nil {
		say(stderr, "overtruss: locate repository: %v\n", err)
		return exitAllowanceInvalid
	}
	return allowancesCmdAt(ctx, stdout, stderr, repo, args)
}

func allowancesCmdAt(ctx context.Context, stdout, stderr io.Writer, repo string, args []string) int {
	if len(args) != allowanceArgumentCount {
		say(stderr, "usage: overtruss allowances BASE_COMMIT CANDIDATE_COMMIT\n")
		return exitAllowanceInvalid
	}
	report, err := compareAllowances(ctx, strings.TrimSpace(repo), args[0], args[1])
	if err != nil {
		say(stderr, "overtruss: allowances: %v\n", err)
		return exitAllowanceInvalid
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		say(stderr, "overtruss: allowances: encode report: %v\n", err)
		return exitAllowanceInvalid
	}
	if _, err := fmt.Fprintf(stdout, "%s\n", data); err != nil {
		say(stderr, "overtruss: allowances: write report: %v\n", err)
		return exitAllowanceInvalid
	}
	if len(report.ApprovalRequired) > 0 {
		return exitAllowanceApproval
	}
	if len(report.RatchetGrowth) > 0 {
		return exitAllowanceGrowth
	}
	return 0
}

func compareAllowances(ctx context.Context, repo, baseID, candidateID string) (allowanceComparison, error) {
	base, err := readRevision(ctx, repo, baseID)
	if err != nil {
		return allowanceComparison{}, fmt.Errorf("base revision: %w", err)
	}
	candidate, err := readRevision(ctx, repo, candidateID)
	if err != nil {
		return allowanceComparison{}, fmt.Errorf("candidate revision: %w", err)
	}
	report := allowanceComparison{
		Base:               baseID,
		Candidate:          candidateID,
		RatchetGrowth:      []ratchetDelta{},
		RatchetReductions:  []ratchetDelta{},
		PolicyStrengthened: []policyChange{},
		ApprovalRequired:   []policyChange{},
	}
	for code, oldTruss := range base.trusses {
		newTruss, exists := candidate.trusses[code]
		if isEnforced(oldTruss.Mode) {
			if !exists {
				report.ApprovalRequired = append(report.ApprovalRequired, policyChange{Code: code, Reason: "enforced truss removed"})
				continue
			}
			reportPolicyChanges(&report, oldTruss, newTruss)
		}
		if oldTruss.Mode == engine.ModeRatchet && newTruss.Mode == engine.ModeBlock {
			if baseline, exists := base.baselines[code]; exists && baseline.counts.Total() == 0 {
				report.PolicyStrengthened = append(report.PolicyStrengthened, policyChange{Code: code, Reason: "empty ratchet promoted to block"})
			}
		}
	}
	for code, newTruss := range candidate.trusses {
		if _, exists := base.trusses[code]; !exists && isEnforced(newTruss.Mode) {
			report.PolicyStrengthened = append(report.PolicyStrengthened, policyChange{Code: code, Reason: "enforced truss added"})
		}
	}
	for code, candidateBaseline := range candidate.baselines {
		baseBaseline, exists := base.baselines[code]
		if !exists {
			baseBaseline = revisionBaseline{counts: engine.Baseline{}}
		}
		growth, reductions := compareBaselineCounts(code, baseBaseline, candidateBaseline)
		if len(growth.Added)+len(growth.Increased) > 0 {
			report.RatchetGrowth = append(report.RatchetGrowth, growth)
		}
		if len(reductions.Removed)+len(reductions.Decreased) > 0 {
			report.RatchetReductions = append(report.RatchetReductions, reductions)
		}
	}
	for code, baseBaseline := range base.baselines {
		if _, exists := candidate.baselines[code]; exists {
			continue
		}
		empty := revisionBaseline{counts: engine.Baseline{}}
		growth, reductions := compareBaselineCounts(code, baseBaseline, empty)
		if len(growth.Added)+len(growth.Increased) > 0 {
			report.RatchetGrowth = append(report.RatchetGrowth, growth)
		}
		if len(reductions.Removed)+len(reductions.Decreased) > 0 {
			report.RatchetReductions = append(report.RatchetReductions, reductions)
		}
	}
	sort.Slice(report.RatchetGrowth, func(i, j int) bool { return report.RatchetGrowth[i].Code < report.RatchetGrowth[j].Code })
	sort.Slice(report.RatchetReductions, func(i, j int) bool { return report.RatchetReductions[i].Code < report.RatchetReductions[j].Code })
	sortPolicyChanges(report.PolicyStrengthened)
	sortPolicyChanges(report.ApprovalRequired)
	return report, nil
}

func readRevision(ctx context.Context, repo, commit string) (revisionSnapshot, error) {
	if !validCommitID(commit) {
		return revisionSnapshot{}, fmt.Errorf("commit must be a full 40- or 64-character hexadecimal object ID: %q", commit)
	}
	commit = strings.ToLower(commit)
	typeName, commitData, err := readGitObject(ctx, repo, commit)
	if err != nil {
		return revisionSnapshot{}, fmt.Errorf("read commit %s: %w", commit, err)
	}
	if strings.TrimSpace(typeName) != "commit" {
		return revisionSnapshot{}, fmt.Errorf("object %s is not a commit", commit)
	}
	treeID, err := commitTreeID(commitData, len(commit))
	if err != nil {
		return revisionSnapshot{}, err
	}
	registryBytes, err := gitBlob(ctx, repo, treeID, len(commit)/hexCharactersPerByte, "truss/registry.yml")
	if err != nil {
		return revisionSnapshot{}, fmt.Errorf("read truss/registry.yml: %w", err)
	}
	registry, err := engine.ParseRegistry(registryBytes)
	if err != nil {
		return revisionSnapshot{}, fmt.Errorf("parse truss/registry.yml: %w", err)
	}
	snapshot := revisionSnapshot{
		trusses:   make(map[engine.Code]engine.Truss, len(registry.Trusses)),
		baselines: make(map[engine.Code]revisionBaseline),
	}
	for _, truss := range registry.Trusses {
		snapshot.trusses[truss.ID] = truss
		if truss.Mode != engine.ModeRatchet {
			continue
		}
		baseline, err := committedBaseline(ctx, repo, treeID, len(commit)/hexCharactersPerByte, truss)
		if err != nil {
			return revisionSnapshot{}, fmt.Errorf("truss %s baseline %s: %w", truss.ID, truss.Baseline, err)
		}
		snapshot.baselines[truss.ID] = baseline
	}
	return snapshot, nil
}

func committedBaseline(ctx context.Context, repo, tree string, idBytes int, truss engine.Truss) (revisionBaseline, error) {
	if truss.Control.Tool == engine.ToolScan && truss.Control.Check == scan.CheckImportEdges {
		data, err := gitBlob(ctx, repo, tree, idBytes, architectureTarget)
		if err == nil {
			counts, parseErr := parseTargetEdgeAllowlist(data)
			if parseErr != nil {
				return revisionBaseline{}, fmt.Errorf("%s: %w", architectureTarget, parseErr)
			}
			return revisionBaseline{path: architectureTarget, counts: counts}, nil
		}
		if !errors.Is(err, errMissingGitPath) {
			return revisionBaseline{}, err
		}
	}
	data, err := gitBlob(ctx, repo, tree, idBytes, truss.Baseline)
	if err != nil {
		return revisionBaseline{}, err
	}
	counts, err := engine.ParseBaseline(bytes.NewReader(data))
	return revisionBaseline{path: truss.Baseline, counts: counts}, err
}

var errMissingGitPath = errors.New("missing committed path")

func validCommitID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f') || (char >= 'A' && char <= 'F')) {
			return false
		}
	}
	return true
}

func validateGitPath(value string) error {
	if value == "" || strings.ContainsAny(value, "\\\x00\r\n\t") || strings.HasPrefix(value, "/") || path.Clean(value) != value {
		return fmt.Errorf("unsafe or non-normalized repository path %q", value)
	}
	for _, part := range strings.Split(value, "/") {
		if part == ".." || part == "." || part == "" {
			return fmt.Errorf("unsafe repository path %q", value)
		}
	}
	return nil
}

func gitBlob(ctx context.Context, repo, rootTree string, objectIDBytes int, file string) ([]byte, error) {
	if err := validateGitPath(file); err != nil {
		return nil, err
	}
	components := strings.Split(file, "/")
	currentTree := rootTree
	for index, component := range components {
		typeName, data, err := readGitObject(ctx, repo, currentTree)
		if err != nil {
			return nil, err
		}
		if typeName != "tree" {
			return nil, fmt.Errorf("path component for %q is not a tree", file)
		}
		entries, err := parseGitTree(data, objectIDBytes)
		if err != nil {
			return nil, fmt.Errorf("parse tree for %q: %w", file, err)
		}
		entry, exists := entries[component]
		if !exists {
			return nil, fmt.Errorf("%w %q", errMissingGitPath, file)
		}
		last := index == len(components)-1
		if !last {
			if entry.mode != "40000" {
				return nil, fmt.Errorf("path component %q is not a directory", component)
			}
			currentTree = entry.objectID
			continue
		}
		if entry.mode != "100644" && entry.mode != "100755" {
			return nil, fmt.Errorf("committed path %q is not a regular file (mode %s)", file, entry.mode)
		}
		blobType, blob, err := readGitObject(ctx, repo, entry.objectID)
		if err != nil {
			return nil, err
		}
		if blobType != "blob" {
			return nil, fmt.Errorf("committed path %q is not a blob", file)
		}
		return blob, nil
	}
	return nil, fmt.Errorf("committed path %q is missing", file)
}

func gitRoot(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse --show-toplevel: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

type gitTreeEntry struct {
	mode     string
	objectID string
}

func readGitObject(ctx context.Context, repo, objectID string) (string, []byte, error) {
	if !validCommitID(objectID) {
		return "", nil, fmt.Errorf("invalid Git object ID %q", objectID)
	}
	cmd := exec.CommandContext(ctx, "git", "--no-pager", "--no-replace-objects", "cat-file", "--batch")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader(objectID + "\n")
	output, err := cmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("git cat-file --batch: %w", err)
	}
	headerEnd := bytes.IndexByte(output, '\n')
	if headerEnd < 0 {
		return "", nil, errors.New("git cat-file --batch returned no header")
	}
	fields := strings.Fields(string(output[:headerEnd]))
	if len(fields) != 3 || !strings.EqualFold(fields[0], objectID) {
		return "", nil, fmt.Errorf("git object %s is missing or returned a malformed header", objectID)
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil || size < 0 {
		return "", nil, fmt.Errorf("git object %s has an invalid size", objectID)
	}
	start := headerEnd + 1
	end := start + size
	if end >= len(output) || output[end] != '\n' || end+1 != len(output) {
		return "", nil, fmt.Errorf("git object %s has malformed content framing", objectID)
	}
	return fields[1], bytes.Clone(output[start:end]), nil
}

func commitTreeID(commitData []byte, objectIDLength int) (string, error) {
	lineEnd := bytes.IndexByte(commitData, '\n')
	if lineEnd < 0 {
		return "", errors.New("commit has no tree header")
	}
	fields := strings.Fields(string(commitData[:lineEnd]))
	if len(fields) != 2 || fields[0] != "tree" || len(fields[1]) != objectIDLength || !validCommitID(fields[1]) {
		return "", errors.New("commit has an invalid tree header")
	}
	return fields[1], nil
}

func parseGitTree(data []byte, objectIDBytes int) (map[string]gitTreeEntry, error) {
	entries := make(map[string]gitTreeEntry)
	for offset := 0; offset < len(data); {
		modeEnd := bytes.IndexByte(data[offset:], ' ')
		if modeEnd < 0 {
			return nil, errors.New("entry has no mode separator")
		}
		modeEnd += offset
		nameStart := modeEnd + 1
		nameEnd := bytes.IndexByte(data[nameStart:], 0)
		if nameEnd < 0 {
			return nil, errors.New("entry has no name terminator")
		}
		nameEnd += nameStart
		objectStart := nameEnd + 1
		objectEnd := objectStart + objectIDBytes
		if objectEnd > len(data) {
			return nil, errors.New("entry has truncated object ID")
		}
		name := string(data[nameStart:nameEnd])
		if name == "" {
			return nil, errors.New("entry has empty name")
		}
		if _, duplicate := entries[name]; duplicate {
			return nil, fmt.Errorf("duplicate tree entry %q", name)
		}
		entries[name] = gitTreeEntry{mode: string(data[offset:modeEnd]), objectID: hex.EncodeToString(data[objectStart:objectEnd])}
		offset = objectEnd
	}
	return entries, nil
}

func compareBaselineCounts(code engine.Code, base, candidate revisionBaseline) (ratchetDelta, ratchetDelta) {
	growth := ratchetDelta{Code: code, BaseBaseline: base.path, CandidateBaseline: candidate.path}
	reductions := ratchetDelta{Code: code, BaseBaseline: base.path, CandidateBaseline: candidate.path}
	keys := make([]string, 0, len(base.counts)+len(candidate.counts))
	for key := range base.counts {
		keys = append(keys, key)
	}
	for key := range candidate.counts {
		if _, exists := base.counts[key]; !exists {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		before, hadBefore := base.counts[key]
		after, hasAfter := candidate.counts[key]
		switch {
		case !hadBefore && hasAfter:
			growth.Added = append(growth.Added, baselineCount{Key: key, Count: after})
		case hadBefore && !hasAfter:
			reductions.Removed = append(reductions.Removed, baselineCount{Key: key, Count: before})
		case after > before:
			growth.Increased = append(growth.Increased, baselineChange{Key: key, From: before, To: after})
		case after < before:
			reductions.Decreased = append(reductions.Decreased, baselineChange{Key: key, From: before, To: after})
		}
	}
	return growth, reductions
}

func isEnforced(mode engine.Mode) bool {
	return mode == engine.ModeBlock || mode == engine.ModeRatchet || mode == engine.ModeReview
}

func reportPolicyChanges(report *allowanceComparison, before, after engine.Truss) {
	if modeWeakened(before.Mode, after.Mode) {
		report.ApprovalRequired = append(report.ApprovalRequired, policyChange{
			Code: before.ID, Reason: fmt.Sprintf("mode demoted from %s to %s", before.Mode, after.Mode),
		})
	} else if before.Mode != after.Mode {
		report.PolicyStrengthened = append(report.PolicyStrengthened, policyChange{
			Code: before.ID, Reason: fmt.Sprintf("mode promoted from %s to %s", before.Mode, after.Mode),
		})
	}

	var removed []engine.Point
	for _, point := range before.Points {
		if !slices.Contains(after.Points, point) {
			removed = append(removed, point)
		}
	}
	if len(removed) > 0 {
		sort.Slice(removed, func(i, j int) bool { return removed[i] < removed[j] })
		report.ApprovalRequired = append(report.ApprovalRequired, policyChange{Code: before.ID, Reason: "enforcement points removed", Points: removed})
	}
	if scopeNarrowed(before.Control.Include, after.Control.Include) {
		report.ApprovalRequired = append(report.ApprovalRequired, policyChange{Code: before.ID, Reason: "control include scope narrowed"})
	}
	if before.Rule != after.Rule {
		report.ApprovalRequired = append(report.ApprovalRequired, policyChange{Code: before.ID, Reason: "enforced rule changed"})
	}
	if before.Control.Tool != after.Control.Tool ||
		before.Control.Check != after.Control.Check ||
		!slices.Equal(before.Control.Linters, after.Control.Linters) ||
		!slices.Equal(before.Control.Command, after.Control.Command) ||
		before.Control.Input != after.Control.Input {
		report.ApprovalRequired = append(report.ApprovalRequired, policyChange{Code: before.ID, Reason: "enforcement control changed"})
	}
	if before.Control.Target > after.Control.Target {
		report.ApprovalRequired = append(report.ApprovalRequired, policyChange{Code: before.ID, Reason: fmt.Sprintf("coverage target lowered from %d to %d", before.Control.Target, after.Control.Target)})
	} else if before.Control.Target < after.Control.Target {
		report.PolicyStrengthened = append(report.PolicyStrengthened, policyChange{Code: before.ID, Reason: fmt.Sprintf("coverage target raised from %d to %d", before.Control.Target, after.Control.Target)})
	}
}

func modeWeakened(before, after engine.Mode) bool {
	switch before {
	case engine.ModeBlock:
		return after != engine.ModeBlock
	case engine.ModeRatchet:
		return after != engine.ModeRatchet && after != engine.ModeBlock
	case engine.ModeReview:
		return after != engine.ModeReview && after != engine.ModeBlock
	case engine.ModeObserve:
		return false
	}
	return false
}

func scopeNarrowed(before, after []string) bool {
	if len(before) == 0 {
		return len(after) > 0
	}
	if len(after) == 0 {
		return false
	}
	for _, oldScope := range before {
		covered := false
		for _, newScope := range after {
			if oldScope == newScope || (strings.HasSuffix(newScope, "/") && strings.HasPrefix(oldScope, newScope)) {
				covered = true
				break
			}
		}
		if !covered {
			return true
		}
	}
	return false
}

func sortPolicyChanges(changes []policyChange) {
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Code != changes[j].Code {
			return changes[i].Code < changes[j].Code
		}
		return changes[i].Reason < changes[j].Reason
	})
}
