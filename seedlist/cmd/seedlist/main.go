// Command seedlist prints the recipe list a pass-1 seed dispatch must name, one
// space-separated line in seed/order.txt order, ready to paste into the
// `recipes` input.
//
//	seedlist --overlay <recipes clone> [--order seed/order.txt] [--set go-zpkg/base-toolchain]
//
// The overlay is a checkout of go-zpkg/recipes at the overlay_ref being
// dispatched; the list is the union described in package seedlist, each project
// spelled with the version constraint the toolchain puts on it, if any.
package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-zpkg/packages/seedlist"
	"github.com/spf13/cobra"
)

var osExit = os.Exit

func main() { osExit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	cmd := RootCmd()
	cmd.SetArgs(args)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(stderr, "seedlist:", err)
		return 1
	}
	return 0
}

// RootCmd builds the command.
func RootCmd() *cobra.Command {
	var overlay, order, set string
	cmd := &cobra.Command{
		Use:           "seedlist --overlay <recipes checkout>",
		Short:         "print the recipe list a pass-1 seed dispatch must name",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if overlay == "" {
				return fmt.Errorf("--overlay is required: a checkout of go-zpkg/recipes at the overlay_ref")
			}
			src, err := os.ReadFile(filepath.Join(overlay, "projects", set, "package.hcl"))
			if err != nil {
				return err
			}
			members, err := seedlist.Members(src, set)
			if err != nil {
				return err
			}
			f, err := os.Open(order)
			if err != nil {
				return err
			}
			defer f.Close()
			ordered, err := seedlist.ReadOrder(f)
			if err != nil {
				return err
			}
			cons, err := seedlist.ToolchainConstraints()
			if err != nil {
				return err
			}
			list := seedlist.Spell(seedlist.InOrder(seedlist.Union(members), ordered), cons)
			fmt.Fprintln(cmd.OutOrStdout(), strings.Join(list, " "))
			return nil
		},
	}
	cmd.Flags().StringVar(&overlay, "overlay", "", "checkout of go-zpkg/recipes at the overlay_ref")
	cmd.Flags().StringVar(&order, "order", "seed/order.txt", "the seed build order")
	cmd.Flags().StringVar(&set, "set", seedlist.ToolchainSet, "the recipes set whose members a seed pass builds")
	return cmd
}
