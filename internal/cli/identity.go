package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/colligo-go/scribo/internal/db/sqlite"
	"github.com/colligo-go/scribo/internal/exitcode"
	"github.com/colligo-go/scribo/internal/identity"
	"github.com/colligo-go/scribo/internal/writer"
	"github.com/spf13/cobra"
)

const ingestSomalierExamples = `  # individuals.txt has one individual per line, with its samples: SRR0000001,SRR0000002
  somalier relate --groups individuals.txt extracted/*.somalier
  scribo ingest somalier --db study.db --groups individuals.txt somalier.pairs.tsv

  # a study with one sample of each individual
  scribo ingest somalier --db study.db --groups /dev/null somalier.pairs.tsv

  # the results that the swapped samples reach
  scribo stale --db study.db`

const ingestNGSCheckMateExamples = `  # individuals.txt has one individual per line, with its samples: SRR0000001,SRR0000002
  scribo ingest ngscheckmate --db study.db --groups individuals.txt output_all.txt

  # the results that the swapped samples reach
  scribo stale --db study.db`

const groupsUsage = "file of the samples of each individual, one line for each: SAMPLE,SAMPLE,..."

func newIngestSomalierCommand(options *globalOptions) *cobra.Command {
	var groups string
	var relatednessMin float64
	var minSites int

	command := &cobra.Command{
		Use:   "somalier --db DB --groups GROUPS FILE [--relatedness-min N] [--min-sites N]",
		Short: "Find samples that are not of the individual they are declared to be",
		Long: `Compare what somalier relate saw of each pair of samples, in the file that
ends in .pairs.tsv, with the individuals declared in --groups. Two samples
declared the same individual that somalier sees as two, or declared different
that it sees as one, contradict the declaration. The FASTQs that Colligo holds
for both are marked identity_mismatch: colligo status shows them as invalid,
and scribo stale lists the results made from them. Which of the two is wrong,
the pair does not say.

--groups is the file that somalier relate takes in its own --groups: a line
for each individual, with its samples separated by commas. Write it from what
you know of the samples, not from the .groups.tsv of somalier, which is what
it saw. A sample in no line is an individual of its own, and an empty file
says so of every sample. A line that ends with a tab and a relatedness below
0.8 is of relatives, and is skipped. Identical twins have the same genotype:
put them in one line.

Two samples are one individual from a relatedness of 0.8, or
--relatedness-min; siblings, and a parent and a child, are near 0.5. A tumour
that lost part of its genome can be below 0.8. A pair with fewer than 400
sites in common, or --min-sites, is not evaluated, with a not_evaluated
warning: without data somalier gives a relatedness of 0.

What a pair cannot show: two individuals swapped with all of their samples, as
when each has only one, look as they should.

A mismatch is taken back when every pair behind it is imported again, with
enough data, and agrees with --groups. When a file was wrong, correct it, run
somalier again and import what it wrote. When --groups was wrong, or a sample
is left out of the study because nobody knows whose it is, correct its line
and import the same file again. Past some hundreds of samples somalier leaves
out pairs that look unrelated; SOMALIER_REPORT_ALL_PAIRS=1 makes it write all.

Each name must be the accession or the id of a sample of the Colligo study in
the same database, which must not be restricted. A FASTQ newer than FILE
refuses it all. Nothing is printed on success, and the exit status is 0 with
or without a contradiction, which is a warning: the commands that fail are
scribo stale and colligo status --require-complete.`,
		Example: ingestSomalierExamples,
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !(relatednessMin > 0 && relatednessMin <= 1) {
				return usageFor("ingest somalier", "--relatedness-min must be greater than 0 and at most 1, not %v", relatednessMin)
			}
			if minSites < 1 {
				return usageFor("ingest somalier", "--min-sites must be at least 1, not %d", minSites)
			}
			return ingestIdentity(command, args, options, "ingest somalier", groups, func(file io.Reader) (identity.Comparison, error) {
				return identity.ReadSomalier(file, relatednessMin, minSites)
			})
		},
	}
	command.Flags().StringVar(&groups, "groups", "", groupsUsage)
	command.Flags().Float64Var(&relatednessMin, "relatedness-min", identity.OneIndividual, "relatedness from which two samples are one individual")
	command.Flags().IntVar(&minSites, "min-sites", 400, "sites in common below which a pair is not evaluated")
	return command
}

func newIngestNGSCheckMateCommand(options *globalOptions) *cobra.Command {
	var groups string

	command := &cobra.Command{
		Use:   "ngscheckmate --db DB --groups GROUPS FILE",
		Short: "Find samples that are not of the individual they are declared to be",
		Long: `Compare what NGSCheckMate saw of each pair of samples, in the file that ends
in _all.txt, with the individuals declared in --groups. It is scribo ingest
somalier for another tool: its help says what goes in --groups, what is marked,
how a mismatch is taken back and what a pair cannot show.

Two samples are one individual when NGSCheckMate says matched. A pair with a
mean depth of 0.5 or less is not evaluated, with a not_evaluated warning.

NGSCheckMate names a sample by its VCF. The name is taken up to .vcf, without
the .ngscheckmate that nf-core/sarek adds, so SRR0000001.ngscheckmate.vcf is
SRR0000001. It must then be the accession or the id of a sample of the Colligo
study in the same database, which must not be restricted.`,
		Example: ingestNGSCheckMateExamples,
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			return ingestIdentity(command, args, options, "ingest ngscheckmate", groups, identity.ReadNGSCheckMate)
		},
	}
	command.Flags().StringVar(&groups, "groups", "", groupsUsage)
	return command
}

func ingestIdentity(command *cobra.Command, args []string, options *globalOptions, name, groupsPath string, read func(io.Reader) (identity.Comparison, error)) error {
	if err := requireDatabase(options, name); err != nil {
		return err
	}
	if command.Flags().Changed("table") {
		return usageFor(name, "--table is not for this command, which writes to no table")
	}
	if groupsPath == "" {
		return usageFor(name, "--groups is required; an empty file says that each sample is of an individual of its own")
	}
	groups, err := readNamed(groupsPath, identity.ReadGroups)
	if err != nil {
		return err
	}
	comparison, err := readNamed(args[0], read)
	if err != nil {
		return err
	}
	info, err := os.Stat(args[0])
	if err != nil {
		return inputError(err, args[0])
	}
	stderr := command.ErrOrStderr()
	return writer.Identity(command.Context(), sqlite.New(), writer.IdentityRequest{
		DB: options.db, File: args[0], MadeAt: info.ModTime(), Comparison: comparison, Groups: groups,
		BusyTimeout: options.busyTimeout, Run: runMeta(argvShape(command, args), ""),
	}, func(warning exitcode.Warning) { fmt.Fprint(stderr, warning.Format()) })
}

func readNamed[T any](path string, read func(io.Reader) (T, error)) (T, error) {
	file, err := openInput(path)
	if err != nil {
		var none T
		return none, err
	}
	defer file.Close()
	content, err := read(file)
	if err != nil {
		return content, readError(exitcode.In(path, err), path)
	}
	return content, nil
}
