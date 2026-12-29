package neon

import (
	"fmt"
	"strings"
)

// Error is the message the API sent, after its code, such as "PROJECT_NOT_FOUND: project not found".
func (e *GeneralError) Error() string { return codeMessage(string(e.Code), e.Message) }

// Error is the message the API sent, after its code.
func (e *BranchAiGatewayNotEnabled) Error() string { return codeMessage(e.Code, e.Message) }

// Error is the message the API sent, after its code.
func (e *BranchStorageNotEnabled) Error() string { return codeMessage(e.Code, e.Message) }

// Error is the message the API sent, after its code.
func (e *ProjectBranchLogsInvalidQuery) Error() string { return codeMessage(e.Code, e.Message) }

// Error is the message the API sent, after its code.
func (e *ProjectBranchLogsNotAvailable) Error() string { return codeMessage(e.Code, e.Message) }

// Error lists why the target account's plan cannot take the project, each reason after its code.
func (e *AcceptProjectTransferRequestSatisfiesPlanError) Error() string {
	reasons := make([]string, len(e.Reasons))
	for i, r := range e.Reasons {
		reasons[i] = codeMessage(r.Code, r.Message)
	}

	return "plan not satisfied: " + strings.Join(reasons, "; ")
}

// Error lists the limits the account does not satisfy, each with the value it needs and the one it has.
func (e *LimitsUnsatisfiedResponse) Error() string {
	limits := make([]string, len(e.Limits))
	for i, l := range e.Limits {
		limits[i] = fmt.Sprintf("%s: expected %s, actual %s", l.Name, l.Expected, l.Actual)
	}

	return "limits unsatisfied: " + strings.Join(limits, "; ")
}

// Error lists the projects whose integration stands in the way, each with that integration.
func (e *ProjectsWithIntegrationResponse) Error() string {
	projects := make([]string, len(e.Projects))
	for i, p := range e.Projects {
		projects[i] = p.ID + " (" + p.Integration + ")"
	}

	return "projects with integration: " + strings.Join(projects, ", ")
}

func codeMessage(code, message string) string {
	if code == "" {
		return message
	}

	return code + ": " + message
}
