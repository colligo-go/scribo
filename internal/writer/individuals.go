package writer

import (
	"context"
	"slices"
	"time"

	"github.com/colligo-go/scribo/internal/db"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/identity"
	"github.com/colligo-go/scribo/internal/validate"
)

type IdentityRequest struct {
	DB         string
	File       string
	MadeAt     time.Time
	Comparison identity.Comparison
	Groups     [][]string
	Open       db.OpenOptions
	Run        db.RunMeta
}

func Identity(ctx context.Context, backend db.Backend, req IdentityRequest, warn func(exitcode.Warning)) error {
	return exitcode.Interrupted(ctx, recordIdentity(ctx, backend, req, warn))
}

func recordIdentity(ctx context.Context, backend db.Backend, req IdentityRequest, warn func(exitcode.Warning)) error {
	if err := open(ctx, backend, req.DB, req.Open, warn); err != nil {
		return err
	}
	defer backend.Close()
	if err := validate.InputsToMark(backend); err != nil {
		return err
	}
	study, _ := backend.Study()
	if !study.TellsNamesApart() {
		return exitcode.New(exitcode.Database, exitcode.CodeRestrictedStudy,
			exitcode.Say("this restricted study has no salt to make the ids of its samples, and a mismatch without them could never be taken back"),
			"Colligo gives the salt to a study that it creates as restricted; with a public one, leave --restricted out")
	}
	judged, err := judge(ctx, backend, study, req)
	if err != nil {
		return err
	}
	planned, err := planIdentity(ctx, backend, req, judged, warn)
	if err != nil {
		return err
	}
	var standing []string
	err = signalInRun(ctx, backend, req.Run, warn, func(runID int64) (err error) {
		standing, err = writeIdentity(ctx, backend, judged, planned, runID)
		return err
	})
	if err != nil {
		return err
	}
	for _, pair := range judged.Contradictions {
		warn(exitcode.Warning{
			Code: exitcode.CodeIdentityMismatch, Message: judged.Describe(pair),
			Context: exitcode.Say("the FASTQs of both are marked, and scribo stale lists the results made from them"),
		})
	}
	notCompared(judged, standing, req.File, warn)
	return nil
}

func judge(ctx context.Context, backend db.Backend, study db.Study, req IdentityRequest) (identity.Judgement, error) {
	accessions := map[string]string{}
	resolve := func(names []string) ([]string, error) {
		resolved := make([]string, len(names))
		for i, name := range names {
			accession, known := accessions[name]
			if !known {
				var err error
				if accession, err = backend.ResolveSample(ctx, name); err != nil {
					return nil, err
				}
				accessions[name] = accession
			}
			resolved[i] = accession
		}
		return resolved, nil
	}

	comparison := req.Comparison
	comparison.Pairs = slices.Clone(comparison.Pairs)
	for i, pair := range comparison.Pairs {
		resolved, err := resolve(pair.Samples[:])
		if err != nil {
			return identity.Judgement{}, exitcode.In(req.File, err)
		}
		comparison.Pairs[i].Samples = [2]string(resolved)
	}
	groups := make([][]string, len(req.Groups))
	for i, group := range req.Groups {
		var err error
		if groups[i], err = resolve(group); err != nil {
			return identity.Judgement{}, exitcode.In(exitcode.Public("--groups"), err)
		}
	}
	judged, err := identity.Judge(study, comparison, groups)
	return judged, exitcode.In(req.File, err)
}

type identityPlan struct {
	sample string
	roots  []string
}

func planIdentity(ctx context.Context, backend db.Backend, req IdentityRequest, judged identity.Judgement, warn func(exitcode.Warning)) ([]identityPlan, error) {
	invalidated, err := backend.InvalidatedFiles(ctx)
	if err != nil {
		return nil, err
	}
	mismatched := map[string]bool{}
	for _, file := range invalidated {
		mismatched[file.Root] = mismatched[file.Root] || file.Reason == db.ReasonIdentityMismatch
	}
	var planned []identityPlan
	for _, sample := range judged.Samples() {
		fastqs, err := fastqsOf(ctx, backend, sample)
		if err != nil {
			return nil, err
		}
		if !judged.Speaks(sample) && !slices.ContainsFunc(fastqs, func(fastq db.Fastq) bool { return mismatched[fastq.Root] }) {
			continue
		}
		paths, err := pathsOf(req.DB, fastqs, req.MadeAt, "fetch it with Colligo: a signal is about the bytes of a file")
		if err != nil {
			return nil, exitcode.In(exitcode.Name(sample), err)
		}
		plan := identityPlan{sample: sample, roots: make([]string, len(paths))}
		for i, path := range paths {
			if plan.roots[i], err = rootOf(ctx, backend, req.DB, path, warn); err != nil {
				return nil, exitcode.In(exitcode.Name(sample), err)
			}
		}
		planned = append(planned, plan)
	}
	return planned, nil
}

func writeIdentity(ctx context.Context, backend db.Backend, judged identity.Judgement, planned []identityPlan, runID int64) ([]string, error) {
	tx, err := backend.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var confirmed, mismatched []db.Signal
	var standing []string
	for _, plan := range planned {
		for _, root := range plan.roots {
			last, found, err := tx.LastIdentity(ctx, root, judged.Source)
			if err != nil {
				return nil, err
			}
			mismatch := ""
			if found && last.Signal == db.SignalIdentityMismatch {
				mismatch = last.Detail
			}
			word, err := judged.Word(plan.sample, mismatch)
			if err != nil {
				return nil, err
			}
			signal := db.Signal{Root: root, Signal: word.Signal, Source: judged.Source, Detail: word.Detail}
			switch word.Signal {
			case db.SignalIdentityConfirmed:
				confirmed = append(confirmed, signal)
			case db.SignalIdentityMismatch:
				mismatched = append(mismatched, signal)
			}
			if word.Stands && !slices.Contains(standing, plan.sample) {
				standing = append(standing, plan.sample)
			}
		}
	}
	if err := tx.AppendSignals(ctx, append(confirmed, mismatched...), runID, time.Now()); err != nil {
		return nil, err
	}
	return standing, tx.Commit()
}

func notCompared(judged identity.Judgement, standing []string, file string, warn func(exitcode.Warning)) {
	say := func(message, context exitcode.Text) {
		warn(exitcode.Warning{Code: exitcode.CodeNotEvaluated, Message: message, Context: context})
	}
	if len(judged.Pairs) == 0 {
		say(exitcode.Say("%s compares no samples", file), exitcode.Text{})
	}
	if len(judged.Unevaluated) > 0 {
		say(exitcode.Say("%s: %d of its %d pairs not evaluated, %s", file, len(judged.Unevaluated), len(judged.Pairs), judged.TooLittle), judged.Unseen())
	}
	if len(judged.Absent) > 0 {
		say(exitcode.Say("%s: declared in --groups and not in %s", exitcode.List[exitcode.Name](judged.Absent), file), exitcode.Text{})
	}
	if len(standing) > 0 {
		say(exitcode.Say("%s: the identity_mismatch of before stays, because %s does not evaluate every pair behind it again", exitcode.List[exitcode.Name](standing), file),
			exitcode.Say("it is taken back when each of those pairs is compared again, with enough data, and agrees with --groups"))
	}
}
