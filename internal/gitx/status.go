package gitx

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

type State struct {
	Branch    string `json:"branch"`
	Dirty     int    `json:"dirty_count"`
	Untracked int    `json:"untracked_count"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
	Submodule string `json:"submodules"`
}

func (s State) Clean() bool {
	return s.Dirty == 0 && s.Untracked == 0 && s.Submodule != "dirty"
}

func (s State) Active() bool {
	return s.Ahead > 0 || s.Dirty > 0 || s.Untracked > 0 || s.Submodule == "dirty"
}

func (g Client) Status(ctx context.Context, path, base, baseBranch string) (State, error) {
	state, upstream, err := g.changes(ctx, path, true)
	if err != nil {
		return State{}, err
	}
	if !upstream {
		_, start, err := g.Start(ctx, base, baseBranch)
		if err != nil && !exited(err, 128) {
			return State{}, err
		}
		if err == nil {
			counts, err := g.run(ctx, path, "rev-list", "--left-right", "--count", "HEAD..."+start)
			if err != nil {
				return State{}, err
			}
			if _, err := fmt.Sscan(counts, &state.Ahead, &state.Behind); err != nil {
				return State{}, err
			}
		}
	}
	return state, nil
}

func (g Client) Changes(ctx context.Context, path string) (State, error) {
	state, _, err := g.changes(ctx, path, false)
	return state, err
}

func (g Client) changes(ctx context.Context, path string, branch bool) (State, bool, error) {
	args := []string{"status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignore-submodules=none"}
	if branch {
		args = append(args, "--branch")
	}
	out, err := g.run(ctx, path, args...)
	if err != nil {
		return State{}, false, err
	}
	state, upstream := parseStatus(out)
	submodules, err := g.run(ctx, path, "submodule", "status", "--recursive")
	if err != nil {
		return State{}, false, err
	}
	if submodules == "" {
		state.Submodule = "none"
		return state, upstream, nil
	}

	uninitialized := false
	for _, line := range strings.Split(submodules, "\n") {
		if strings.HasPrefix(line, "-") {
			uninitialized = true
		}
		if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "U") {
			state.Submodule = "dirty"
		}
	}
	// Use a fixed command to get initialized paths, including nested modules.
	// Each module gets its own status check regardless of submodule ignore config.
	paths, err := g.run(ctx, path, "submodule", "foreach", "--recursive", "--quiet", `printf '%s\0' "$PWD"`)
	if err != nil {
		return State{}, false, err
	}
	for _, module := range strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00") {
		if module == "" {
			continue
		}
		out, err := g.run(ctx, module, "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignore-submodules=none")
		if err != nil {
			return State{}, false, err
		}
		child, _ := parseStatus(out)
		if !child.Clean() {
			state.Submodule = "dirty"
		}
	}
	if state.Submodule != "dirty" {
		state.Submodule = "clean"
		if uninitialized {
			state.Submodule = "uninitialized"
		}
	}
	return state, upstream, nil
}

func parseStatus(out string) (State, bool) {
	var state State
	upstream := false
	records := strings.Split(out, "\x00")
	for index := 0; index < len(records); index++ {
		record := records[index]
		switch {
		case strings.HasPrefix(record, "# branch.head "):
			state.Branch = strings.TrimPrefix(record, "# branch.head ")
		case strings.HasPrefix(record, "# branch.ab "):
			fields := strings.Fields(record)
			state.Ahead, _ = strconv.Atoi(strings.TrimPrefix(fields[2], "+"))
			state.Behind, _ = strconv.Atoi(strings.TrimPrefix(fields[3], "-"))
			upstream = true
		case strings.HasPrefix(record, "? "):
			state.Untracked++
		case strings.HasPrefix(record, "1 "), strings.HasPrefix(record, "2 "), strings.HasPrefix(record, "u "):
			state.Dirty++
			fields := strings.Fields(record)
			if strings.HasPrefix(fields[2], "S") && fields[2] != "S..." {
				state.Submodule = "dirty"
			}
			if record[0] == '2' {
				index++ // Git emits the original path as a second NUL-delimited field.
			}
		}
	}
	return state, upstream
}
