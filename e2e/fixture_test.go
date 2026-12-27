package e2e

import (
	"bytes"
	"os"
	"testing"
)

const (
	multiqcFixture  = "../testdata/multiqc/multiqc_data.json"
	nfcoreFixture   = "../testdata/multiqc/nf-core-rnaseq/multiqc_data.json"
	versionsFixture = "../testdata/multiqc/nf-core-rnaseq/multiqc_software_versions.txt"
)

func TestFixtureCarriesNoLocalPath(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{multiqcFixture, nfcoreFixture, versionsFixture} {
		content, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
		for _, home := range []string{"/home/", "/Users/"} {
			if bytes.Contains(content, []byte(home)) {
				t.Errorf("%s holds the local path %q", fixture, home)
			}
		}
	}
}
