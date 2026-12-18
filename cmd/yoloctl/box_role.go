package main

import (
	"encoding/json"
	"fmt"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/spf13/cobra"
)

func newBoxRoleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "role", Short: "Show the instructions assigned to a box"}
	cmd.AddCommand(newBoxRoleShowCmd())
	return cmd
}

func newBoxRoleShowCmd() *cobra.Command {
	var space string
	var asJSON bool
	cmd := &cobra.Command{
		Use: "show BOX", Short: "Show the selected box role",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &space); err != nil {
				return err
			}
			cfg, err := agentbox.Load(space, args[0])
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
					Role     string  `json:"role,omitempty"`
					RoleText *string `json:"role_text,omitempty"`
				}{Role: cfg.Role, RoleText: cfg.RoleText})
			}
			if cfg.Role != "" {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), cfg.Role)
			} else {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "No role assigned.")
			}
			return err
		},
	}
	cmd.Flags().StringVar(&space, "space", defaultSpaceName, "Space containing the box")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the role as JSON")
	return cmd
}
