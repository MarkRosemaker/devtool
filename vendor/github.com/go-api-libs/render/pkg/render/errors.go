package render

import "fmt"

// Error is the message the API sent, after its code where it gave one.
func (e *APIError) Error() string {
	if e.Code == "" {
		return e.Message
	}

	return e.Code + ": " + e.Message
}

// Error is the error the API sent where a sandbox may expose no more ports, with its limit, or the general one.
func (e *ExposeSandboxPortConflict) Error() string {
	switch {
	case e.PortLimitError != nil:
		c := e.PortLimitError
		return fmt.Sprintf("%s: %s (%d of %d ports exposed)", c.Code, c.Message, c.Usage, c.Limit)
	case e.APIError != nil:
		return e.APIError.Error()
	default:
		return "conflict"
	}
}
