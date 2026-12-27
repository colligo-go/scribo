package cli

import (
	"reflect"
	"testing"

	"github.com/spf13/cobra"

	"github.com/colligo-go/scribo/internal/db"
)

func TestArgvShapeNeverContainsValues(t *testing.T) {
	const sentinel = "LEAK-7f3a9c"
	var got db.CommandShape

	root := &cobra.Command{Use: "scribo"}
	child := &cobra.Command{
		Use:  "test",
		Args: cobra.ArbitraryArgs,
		RunE: func(command *cobra.Command, args []string) error {
			got = argvShape(command, args)
			return nil
		},
	}
	child.Flags().String("db", "", "")
	child.Flags().String("table", "", "")
	child.Flags().String("step", "", "")
	root.AddCommand(child)
	root.SetArgs([]string{"test", "--db", sentinel, "--table", sentinel, sentinel})

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}

	want := db.CommandShape{Command: "scribo test", Flags: []string{"db", "table"}, Args: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("argvShape = %+v, want %+v", got, want)
	}
}
