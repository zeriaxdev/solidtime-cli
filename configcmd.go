package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read and change the configuration file",
		Args:  cobra.NoArgs,
	}

	cmd.AddCommand(&cobra.Command{
		Use:     "init",
		Short:   "Write a commented starter config, mode 0600",
		Example: "  solidtime config init",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			if err := writeDefaultConfig(path); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "Wrote %s\nNext: solidtime config set token   (paste the token from Profile -> API Tokens)\n", path)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:     "path",
		Short:   "Print the config file location",
		Example: "  solidtime config path\n  $EDITOR \"$(solidtime config path)\"",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			fmt.Println(path)
			return nil
		},
	})
	return cmd
}
