package output

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
)

// ExitCode is a process exit status with a defined meaning.
type ExitCode int

const (
	ExitOK       ExitCode = 0
	ExitGeneric  ExitCode = 1
	ExitUsage    ExitCode = 2
	ExitManifest ExitCode = 3
	ExitFetch    ExitCode = 4
	ExitInstall  ExitCode = 5
)

// ManifestError wraps a manifest or lockfile failure (exit code 3).
type ManifestError struct{ Err error }

func (e *ManifestError) Error() string { return e.Err.Error() }
func (e *ManifestError) Unwrap() error { return e.Err }

// FetchError wraps a network/auth/source-resolution failure (exit code 4).
type FetchError struct{ Err error }

func (e *FetchError) Error() string { return e.Err.Error() }
func (e *FetchError) Unwrap() error { return e.Err }

// InstallError wraps a filesystem/extraction failure (exit code 5).
type InstallError struct{ Err error }

func (e *InstallError) Error() string { return e.Err.Error() }
func (e *InstallError) Unwrap() error { return e.Err }

// Render writes payload as indented JSON to w when jsonMode is true; otherwise
// it invokes textFn to produce human-readable output.
func Render(w io.Writer, jsonMode bool, payload any, textFn func()) error {
	if !jsonMode {
		textFn()
		return nil
	}
	return writeJSON(w, payload)
}

// errorPayload is what a failed command reports under --json.
type errorPayload struct {
	Error string   `json:"error"`
	Code  ExitCode `json:"code"`
}

// RenderError writes err and the exit code it maps to as indented JSON to w.
func RenderError(w io.Writer, err error, code ExitCode) error {
	return writeJSON(w, errorPayload{Error: err.Error(), Code: code})
}

// writeJSON writes payload to w as indented JSON followed by a newline.
//
// An empty list is always written as [] and never as null, so a consumer can
// iterate a result without checking it first. Names and paths come from archives
// and filesystems that do not guarantee UTF-8, so an invalid byte is replaced
// rather than losing the whole document, and map keys are sorted so equal
// payloads produce equal bytes.
func writeJSON(w io.Writer, payload any) error {
	encoder := jsontext.NewEncoder(w, jsontext.WithIndent("  "), jsontext.AllowInvalidUTF8(true))
	return json.MarshalEncode(encoder, payload, json.Deterministic(true))
}

// CodeFor maps an error to the exit code the process should return.
func CodeFor(err error) ExitCode {
	if err == nil {
		return ExitOK
	}
	if _, ok := errors.AsType[*ManifestError](err); ok {
		return ExitManifest
	}
	if _, ok := errors.AsType[*FetchError](err); ok {
		return ExitFetch
	}
	if _, ok := errors.AsType[*InstallError](err); ok {
		return ExitInstall
	}
	return ExitGeneric
}
