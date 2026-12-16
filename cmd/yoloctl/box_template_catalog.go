package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/spf13/cobra"
)

func newBoxTemplateCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "template", Short: "List, inspect or copy host box templates"}
	cmd.AddCommand(newBoxTemplateListCmd(), newBoxTemplateShowCmd(), newBoxTemplateCopyCmd())
	return cmd
}

func newBoxTemplateListCmd() *cobra.Command {
	var space string
	var asJSON, chatEligible bool
	cmd := &cobra.Command{
		Use: "list", Aliases: []string{"ls"}, Short: "List built-in and user template references",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := templateCatalogRoot()
			if err != nil {
				return err
			}
			refs, err := boxtemplate.TemplateReferences(root)
			if err != nil {
				return err
			}
			if chatEligible {
				eligible := make([]string, 0, len(refs))
				for _, ref := range refs {
					template, err := boxtemplate.Load(root, ref)
					if err != nil {
						return err
					}
					if templateIncludesChat(template) {
						eligible = append(eligible, ref)
					}
				}
				refs = eligible
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(refs)
			}
			for _, ref := range refs {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), ref); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&space, "space", defaultSpaceName, "Current space for an in-box operator")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the references as JSON")
	cmd.Flags().BoolVar(&chatEligible, "chat-enrollment", false, "List templates with a chat-capable choice")
	_ = cmd.Flags().MarkHidden("chat-enrollment")
	return cmd
}

// A variant can become the default when the selected account makes the
// preceding variant unavailable. The final preview still binds the exact choice.
func templateIncludesChat(template boxtemplate.Template) bool {
	choices := []boxtemplate.Settings{template.Settings}
	for _, variant := range template.Variants {
		choices = append(choices, variant.Settings)
	}
	for _, settings := range choices {
		agent := settings.Agent
		if agent == "" {
			agent = "none"
		}
		declared, err := agentbox.DeclaresChat(&agentbox.Config{Agent: agent, Features: settings.Features})
		if err == nil && declared {
			return true
		}
	}
	return false
}

func newBoxTemplateShowCmd() *cobra.Command {
	var space string
	cmd := &cobra.Command{
		Use: "show REF", Short: "Show one template's raw manifest",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := templateCatalogRoot()
			if err != nil {
				return err
			}
			item, err := boxtemplate.ReadTemplateItem(root, args[0])
			if err != nil {
				return catalogLookupError(root, boxtemplate.TemplateKind, args[0], err)
			}
			for _, file := range item.Files {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n", file.Name, file.Data); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&space, "space", defaultSpaceName, "Current space for an in-box operator")
	return cmd
}

func newBoxTemplateCopyCmd() *cobra.Command {
	return &cobra.Command{
		Use: "copy REF NAME", Short: "Copy a template into the host library",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := hostDefinitionRoot()
			if err != nil {
				return err
			}
			held, err := hostcatalog.Acquire(cmd.Context(), root)
			if err != nil {
				return err
			}
			defer func() { _ = held.Close() }()
			src, err := boxtemplate.ReadTemplateItem(held.Root(), args[0])
			if err != nil {
				return err
			}
			item, err := boxtemplate.AddItem(held, boxtemplate.Key{Kind: boxtemplate.TemplateKind, Name: args[1]}, src.Files)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "user/"+item.Key.Name)
			return err
		},
	}
}

func hostDefinitionRoot() (string, error) {
	operator, err := loadOperatorClient()
	if err != nil {
		return "", err
	}
	if operator != nil {
		return "", asUserError(errors.New("host template definitions are edited on the host"))
	}
	return layout.ConfigRoot()
}

func completeTemplates(_ *cobra.Command, _ []string, prefix string) ([]cobra.Completion, cobra.ShellCompDirective) {
	root, err := templateCatalogRoot()
	if err != nil {
		return complete(nil, err)
	}
	refs, err := boxtemplate.TemplateReferences(root)
	refs = slices.DeleteFunc(refs, func(ref string) bool { return !strings.HasPrefix(ref, prefix) })
	return complete(refs, err)
}

func completeTemplateVariants(cmd *cobra.Command, _ []string, prefix string) ([]cobra.Completion, cobra.ShellCompDirective) {
	ref, _ := cmd.Flags().GetString("template")
	if ref == "" {
		return complete(nil, nil)
	}
	root, err := templateCatalogRoot()
	if err != nil {
		return complete(nil, err)
	}
	source, err := boxtemplate.Load(root, ref)
	if err != nil {
		return complete(nil, err)
	}
	var names []string
	for _, variant := range source.Variants {
		if strings.HasPrefix(variant.Name, prefix) {
			names = append(names, variant.Name)
		}
	}
	return complete(names, nil)
}
