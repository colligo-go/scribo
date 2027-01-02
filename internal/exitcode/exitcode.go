package exitcode

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const (
	OK       = 0
	Usage    = 1
	Database = 2
	Data     = 3
	File     = 4
	System   = 5
)

const (
	CodeUsage        = "usage"
	CodeInvalidValue = "invalid_value"
	CodeInternal     = "internal"

	CodeFileNotFound       = "file_not_found"
	CodePermissionDenied   = "permission_denied"
	CodePragmaIneffective  = "pragma_ineffective"
	CodeIOError            = "io_error"
	CodeNetworkFilesystem  = "network_filesystem"
	CodeContractMismatch   = "contract_mismatch"
	CodeDBBusy             = "db_busy"
	CodeConstraintFailed   = "constraint_failed"
	CodeReservedTable      = "reserved_table"
	CodeAmbiguousKey       = "ambiguous_key"
	CodeTableNotFound      = "table_not_found"
	CodeColumnNotFound     = "column_not_found"
	CodeKeyNotFound        = "key_not_found"
	CodeKeyAlreadyExists   = "key_already_exists"
	CodeDuplicateRecord    = "duplicate_record"
	CodeHistoryReconciled  = "history_reconciled"
	CodeHistoryApproximate = "history_approximate"
	CodeKeyMismatch        = "key_mismatch"
	CodeNoUniqueKey        = "no_unique_key"
	CodeInterrupted        = "interrupted"
	CodeUntypedComparison  = "untyped_comparison"
	CodeUnknownSample      = "unknown_sample"
	CodeInputNotFound      = "input_not_found"
	CodeInvalidRules       = "invalid_rules"
	CodeInvariantViolated  = "invariant_violated"
	CodeRuleUnavailable    = "rule_unavailable"
	CodeColligoRequired    = "colligo_required"
	CodeStaleResults       = "stale_results"
	CodeNondeterministic   = "nondeterministic_change"
	CodeInvalidFormat      = "invalid_format"
	CodeBatchFailed        = "batch_failed"
	CodeSyncedPath         = "synced_path"
	CodeInsecurePerms      = "insecure_permissions"
	CodeRunNotFound        = "run_not_found"
	CodeToolVersionUnknown = "tool_version_unknown"
	CodeFileExists         = "file_exists"
	CodeModuleNotFound     = "module_not_found"
	CodeMetricsSkipped     = "metrics_skipped"
	CodeInputUnverified    = "input_unverified"
	CodeSheetIncomplete    = "sheet_incomplete"
	CodeRunUnchanged       = "run_unchanged"
	CodeNotEvaluated       = "not_evaluated"
	CodeOutlierUnmarked    = "outlier_unmarked"
	CodeRestrictedStudy    = "restricted_study"
	CodeIdentityMismatch   = "identity_mismatch"
)

type Error struct {
	Status  int
	Code    string
	Message Text
	Context Text
}

func New(status int, code string, message Text, context Public) *Error {
	return &Error{Status: status, Code: code, Message: message, Context: Say("%s", context)}
}

func (e *Error) Error() string {
	return e.Message.String()
}

func (e *Error) Format(write func(Text) string) string {
	return formatted("ERROR", e.Code, write(e.Message), write(e.Context))
}

func In(where any, err error) error {
	var domain *Error
	if !errors.As(err, &domain) {
		return err
	}
	return &Error{Status: domain.Status, Code: domain.Code, Message: Say("%s: %s", where, domain.Message), Context: domain.Context}
}

type Warning struct {
	Code    string
	Message Text
	Context Text
}

func (w Warning) Format(write func(Text) string) string {
	return formatted("WARNING", w.Code, write(w.Message), write(w.Context))
}

func formatted(kind, code, message, context string) string {
	text := fmt.Sprintf("%s [%s]: %s\n", kind, code, Printable(message))
	if context != "" {
		text += "→ " + Printable(context) + "\n"
	}
	return text
}

func Printable(text string) string {
	var out strings.Builder
	for _, r := range text {
		if unicode.IsGraphic(r) {
			out.WriteRune(r)
			continue
		}
		quoted := strconv.QuoteRune(r)
		out.WriteString(quoted[1 : len(quoted)-1])
	}
	return out.String()
}
