package exitcode

const WarningStatus = -1

type CodeInfo struct {
	Code    string
	Status  int
	Meaning string
}

type StatusInfo struct {
	Status  int
	Meaning string
}

var Statuses = []StatusInfo{
	{OK, "success"},
	{Usage, "usage error: a wrong flag, command or argument"},
	{Database, "database error: the table, the column or the key does not fit, or the contract diverges"},
	{Data, "data error: a value, a sample, an invariant or a record is refused"},
	{File, "file error: a batch, rules or input file is missing or has an invalid format"},
	{System, "system error: disk, permission, lock, I/O, a signal; an error Scribo did not classify"},
}

var Codes = []CodeInfo{
	{CodeUsage, Usage, "a flag, command or argument is wrong"},
	{CodeTableNotFound, Database, "the table does not exist"},
	{CodeColumnNotFound, Database, "a column does not exist in the table"},
	{CodeReservedTable, Database, "the table belongs to Scribo or Colligo"},
	{CodeKeyMismatch, Database, "the key is not exactly one unique key of the table, or not the one its records are kept by"},
	{CodeNoUniqueKey, Database, "the table has no unique key to name its records"},
	{CodeUntypedComparison, Database, "a numeric comparison against a column without a type"},
	{CodeColligoRequired, Database, "the command needs Colligo's tables in the database"},
	{CodeRestrictedStudy, Database, "refused because the study is not recorded as public"},
	{CodeContractMismatch, Database, "a contract table differs from CONTRACT.md"},
	{CodeKeyNotFound, Data, "no record has this key"},
	{CodeKeyAlreadyExists, Data, "the record already exists and --insert-only was given"},
	{CodeDuplicateRecord, Data, "two samples of a report are the same record of the table"},
	{CodeInvalidValue, Data, "a value does not fit its column"},
	{CodeUnknownSample, Data, "the sample is not in Colligo's samples"},
	{CodeInvariantViolated, Data, "a rule of scribo.rules.toml is violated"},
	{CodeStaleResults, Data, "stale results were found"},
	{CodeNondeterministic, Data, "a result changed with the same input and the same tool version"},
	{CodeConstraintFailed, Data, "the database refused a value: NOT NULL, UNIQUE, CHECK or a trigger"},
	{CodeAmbiguousKey, Data, "the key matches more than one record"},
	{CodeRunNotFound, Data, "the run wrote nothing in this table, or is not one of Scribo"},
	{CodeInputNotFound, File, "an --input file does not exist"},
	{CodeInvalidRules, File, "scribo.rules.toml cannot be read or parsed"},
	{CodeFileNotFound, File, "the database or another file does not exist"},
	{CodeInvalidFormat, File, "the file is not in the expected format"},
	{CodeFileExists, File, "the output file exists and --overwrite was not given"},
	{CodeModuleNotFound, File, "the MultiQC report has no such module"},
	{CodeBatchFailed, File, "a line of the batch failed; nothing was written"},
	{CodeDBBusy, System, "another process is writing to the database"},
	{CodePermissionDenied, System, "the file cannot be read or written"},
	{CodeSyncedPath, System, "a restricted study is in a folder that is copied to a cloud"},
	{CodeInsecurePerms, System, "others may read or change a restricted study"},
	{CodePragmaIneffective, System, "a PRAGMA did not take effect"},
	{CodeInternal, System, "an error Scribo did not classify: a bug to report"},
	{CodeIOError, System, "a database error with no more specific code"},
	{CodeInterrupted, System, "a signal ended the command; nothing was written"},
	{CodeRuleUnavailable, WarningStatus, "a rule could not be checked; with --require-rules, an error with exit 3"},
	{CodeNetworkFilesystem, WarningStatus, "the database is not on a filesystem known to be local; journal mode DELETE"},
	{CodeHistoryReconciled, WarningStatus, "a change made outside Scribo was found and recorded"},
	{CodeHistoryApproximate, WarningStatus, "the state at that moment is approximate"},
	{CodeToolVersionUnknown, WarningStatus, "the file does not record the tool version"},
	{CodeMetricsSkipped, WarningStatus, "metrics that are objects or lists were left out"},
	{CodeInputUnverified, WarningStatus, "an input is not under Colligo's custody; its root was computed from the bytes"},
	{CodeSheetIncomplete, WarningStatus, "a sample to run again, or a file of one, could not go into the samplesheet"},
	{CodeRunUnchanged, WarningStatus, "a run to compare changed nothing in this table"},
	{CodeNotEvaluated, WarningStatus, "values, groups or pairs of samples were not evaluated"},
	{CodeOutlierUnmarked, WarningStatus, "an outlier has no input that --signal can mark"},
	{CodeIdentityMismatch, WarningStatus, "two samples are not what is declared of them; the inputs of both were marked"},
}
