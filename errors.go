package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Exit codes are part of the public interface; README documents them.
const (
	exitOK       = 0
	exitFailure  = 1 // API or runtime failure
	exitUsage    = 2 // invalid flags, arguments or input values
	exitNotFound = 3 // a required target does not exist or nothing matched
)

// cliError attaches an exit code and a stable machine-readable code to an error.
type cliError struct {
	exit int
	code string
	err  error
}

func (e *cliError) Error() string { return e.err.Error() }
func (e *cliError) Unwrap() error { return e.err }

func usageErrorf(format string, args ...any) error {
	return &cliError{exit: exitUsage, code: "usage", err: fmt.Errorf(format, args...)}
}

func notFoundf(format string, args ...any) error {
	return &cliError{exit: exitNotFound, code: "not_found", err: fmt.Errorf(format, args...)}
}

// asUsage marks an error from argument or flag parsing as a usage error.
func asUsage(err error) error {
	if err == nil {
		return nil
	}
	return &cliError{exit: exitUsage, code: "usage", err: err}
}

// classify maps any error to its exit code and machine-readable code.
func classify(err error) (int, string) {
	var cli *cliError
	if errors.As(err, &cli) {
		return cli.exit, cli.code
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.Status == http.StatusNotFound:
			return exitNotFound, "not_found"
		case apiErr.Status == http.StatusUnauthorized:
			return exitFailure, "unauthenticated"
		case apiErr.Status == http.StatusForbidden:
			return exitFailure, "forbidden"
		case apiErr.Status == http.StatusUnprocessableEntity:
			return exitFailure, "validation"
		case apiErr.Key != "":
			return exitFailure, apiErr.Key
		default:
			return exitFailure, "api"
		}
	}
	// Cobra reports unknown commands and flag-group violations as plain errors.
	message := err.Error()
	for _, prefix := range []string{"unknown command", "unknown flag", "unknown shorthand flag", "if any flags in the group"} {
		if strings.HasPrefix(message, prefix) {
			return exitUsage, "usage"
		}
	}
	return exitFailure, "error"
}

// errorJSON is the stable shape of an error when --json is active.
type errorJSON struct {
	Error struct {
		Code    string              `json:"code"`
		Message string              `json:"message"`
		Status  int                 `json:"status,omitempty"`
		Details map[string][]string `json:"details,omitempty"`
	} `json:"error"`
}

// reportError writes err to w, as JSON when asJSON, and returns the exit code.
func reportError(w io.Writer, err error, asJSON bool) int {
	exit, code := classify(err)
	if !asJSON {
		fmt.Fprintln(w, "error:", err)
		if code == "unauthenticated" {
			fmt.Fprintln(w, "hint: check your token with 'solidtime doctor'")
		}
		return exit
	}

	var payload errorJSON
	payload.Error.Code = code
	payload.Error.Message = err.Error()
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		payload.Error.Message = apiErr.Message
		payload.Error.Status = apiErr.Status
		payload.Error.Details = apiErr.Fields
	}
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(payload)
	return exit
}
