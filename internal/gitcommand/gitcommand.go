// Package gitcommand builds hardened invocations of the system git binary and
// parses their output. It imports only the standard library, so any layer may
// use it, and it returns plain errors for each caller to wrap in its own
// exit-code category.
package gitcommand

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// SymlinkMode is the mode git records for a symlink. The entry's object holds
// the link target.
const SymlinkMode = "120000"

// Command builds a git invocation that runs in directory. It disables the
// `ext::` remote helper (which would let a crafted URL execute arbitrary
// commands) and credential prompting, so git cannot block waiting on terminal
// input. Variables that would point git at a repository other than the one in
// directory are removed from its environment.
//
// It sets nothing that changes how files are checked out or compared. A caller
// that needs such settings passes its own -c options ahead of the subcommand.
func Command(ctx context.Context, directory string, arguments ...string) *exec.Cmd {
	full := append([]string{"-c", "protocol.ext.allow=never"}, arguments...)
	command := exec.CommandContext(ctx, "git", full...)
	command.Dir = directory
	command.Env = append(cleanEnvironment(os.Environ(), runtime.GOOS), "GIT_TERMINAL_PROMPT=0")
	return command
}

func cleanEnvironment(environment []string, operatingSystem string) []string {
	cleaned := make([]string, 0, len(environment))
	for _, variable := range environment {
		name, _, _ := strings.Cut(variable, "=")
		// Windows matches variable names without regard to case, so git would
		// read "Git_Dir" as GIT_DIR there.
		if operatingSystem == "windows" {
			name = strings.ToUpper(name)
		}
		if isRepositoryVariable(name) {
			continue
		}
		cleaned = append(cleaned, variable)
	}
	return cleaned
}

func isRepositoryVariable(name string) bool {
	switch name {
	case "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_COMMON_DIR",
		"GIT_CONFIG",
		"GIT_CONFIG_COUNT",
		"GIT_CONFIG_PARAMETERS",
		"GIT_DIR",
		"GIT_GRAFT_FILE",
		"GIT_IMPLICIT_WORK_TREE",
		"GIT_INDEX_FILE",
		"GIT_INTERNAL_SUPER_PREFIX",
		"GIT_NO_REPLACE_OBJECTS",
		"GIT_OBJECT_DIRECTORY",
		"GIT_PREFIX",
		"GIT_QUARANTINE_PATH",
		"GIT_REPLACE_REF_BASE",
		"GIT_SHALLOW_FILE",
		"GIT_WORK_TREE":
		return true
	default:
		return strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
	}
}

// IndexEntry is one entry of a repository's index.
type IndexEntry struct {
	// Mode is the six-digit octal file mode, such as SymlinkMode.
	Mode string
	// ObjectID names the blob holding the entry's content.
	ObjectID string
	// Stage is 0 except during an unresolved merge, when one path can have
	// several entries.
	Stage int
	// Path uses "/" separators on every host and is relative to the directory
	// git ran in.
	Path string
}

// ParseIndexEntries parses the output of `git ls-files -s -z`. The -z form is
// required because without it git quotes unusual paths.
func ParseIndexEntries(output []byte) ([]IndexEntry, error) {
	var entries []IndexEntry
	for len(output) > 0 {
		record, rest, terminated := bytes.Cut(output, []byte{0})
		if !terminated {
			return nil, fmt.Errorf("git index entry %q is not terminated", record)
		}
		output = rest

		description, path, found := strings.Cut(string(record), "\t")
		fields := strings.Split(description, " ")
		if !found || path == "" || len(fields) != 3 {
			return nil, fmt.Errorf("malformed git index entry %q", record)
		}
		stage, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("malformed git index entry %q: invalid stage", record)
		}
		entries = append(entries, IndexEntry{Mode: fields[0], ObjectID: fields[1], Stage: stage, Path: path})
	}
	return entries, nil
}
