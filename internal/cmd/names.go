package cmd

import (
	"fmt"
	"os"

	"github.com/MarkRosemaker/devtool/internal/apilibs"
	"github.com/spf13/cobra"
)

// runNamesCmd lists the names in this API library's specification that read as made from paths, for a reviewer.
func runNamesCmd(_ *cobra.Command, _ []string) error {
	spec, err := os.ReadFile("api/openapi.json")
	if err != nil {
		return err
	}

	found, err := apilibs.PathNames(spec)
	if err != nil {
		return fmt.Errorf("api/openapi.json: %w", err)
	}

	if len(found) == 0 {
		fmt.Println("No name in api/openapi.json reads as made from a path.") //nolint:forbidigo

		return nil
	}

	for _, n := range found {
		fmt.Printf("%s %s: %s\n", n.Kind, n.Name, n.Reason) //nolint:forbidigo
	}

	return nil
}
