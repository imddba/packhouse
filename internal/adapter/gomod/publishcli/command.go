package publishcli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func Command() *cobra.Command {
	var o Options
	cmd := &cobra.Command{
		Use:   "go-publish",
		Short: "Package a Go module directory and publish it to a Go hosted repository",
		Long: "Builds the module zip of --dir at --version (or the Git tag pointing at HEAD) and uploads the .mod and .zip " +
			"files to --repository with the token from PKG_TOKEN.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.Token = os.Getenv("PKG_TOKEN")
			res, err := Run(cmd.Context(), o)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "published %s@%s (%d bytes)\n%s\n", res.Module, res.Version, res.ZipSize, res.ZipURL)
			return nil
		},
	}
	cmd.Flags().StringVar(&o.Repository, "repository", os.Getenv("PKG_GO_REPOSITORY"), "URL of the Go hosted repository or a group with a write member; defaults to PKG_GO_REPOSITORY")
	cmd.Flags().StringVar(&o.Dir, "dir", ".", "module root directory containing go.mod")
	cmd.Flags().StringVar(&o.Version, "version", "", "version to publish; defaults to the semver Git tag pointing at HEAD")
	return cmd
}
