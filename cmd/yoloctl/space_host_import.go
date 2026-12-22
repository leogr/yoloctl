package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/buildinfo"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/hostdefinitions"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const hostPartName = "host-definitions.tar"

func importSHA(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func localHostDefinitions(ctx context.Context, root string) (hostdefinitions.Library, error) {
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		return hostdefinitions.Library{}, err
	}
	// The build identity covers all shipped catalog inputs, including the
	// compiled-in feature and capability definitions.
	return hostdefinitions.Inventory(ctx, root, buildinfo.Version, importSHA([]byte(identity)))
}

type hostImportReview struct {
	hostdefinitions.Review
	Definitions map[string]catalogItemReading `json:"definitions"`
	Archive     map[string]catalogBoxReading  `json:"archive_box_readings"`
	Local       map[string]catalogBoxReading  `json:"local_box_readings"`
	Selected    map[string]catalogBoxReading  `json:"selected_box_readings,omitempty"`
	Problems    string                        `json:"selected_problems,omitempty"`
	Consumers   map[string][]string           `json:"known_consumers,omitempty"`
}

type hostSpaceImport struct {
	incoming hostdefinitions.Library
	local    hostdefinitions.Library
	scope    string
	root     string
	plan     hostdefinitions.Plan
	resumeID string
}

func importScope(cmd *cobra.Command, name string, manifest spacearchive.Manifest) (string, error) {
	options := map[string][]string{}
	for _, key := range []string{"backend", "vm-image", "workdir", "no-start"} {
		options[key] = []string{cmd.Flags().Lookup(key).Value.String()}
	}
	options["mount-map"], _ = cmd.Flags().GetStringArray("mount-map")
	raw, err := json.Marshal(struct {
		Space   string
		Archive spacearchive.Manifest
		Options map[string][]string
	}{name, manifest, options})
	return importSHA(raw), err
}

func writeHostPart(ctx context.Context, scratch string) (*os.File, error) {
	root, err := hostdefinitions.CanonicalRoot()
	if err != nil {
		return nil, err
	}
	lock, err := hostcatalog.Acquire(ctx, root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	library, err := localHostDefinitions(ctx, lock.Root())
	if err != nil {
		return nil, err
	}
	host, err := os.OpenFile(filepath.Join(scratch, hostPartName), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := hostdefinitions.Write(ctx, host, library); err != nil {
		return nil, errors.Join(err, host.Close())
	}
	return host, nil
}

func inspectImportSnapshot(ctx context.Context, scratch string, items []hostdefinitions.Item, probe catalogProbe) (catalogReading, error) {
	root, err := os.MkdirTemp(scratch, "catalog-")
	if err != nil {
		return catalogReading{}, err
	}
	defer func() { _ = os.RemoveAll(root) }()
	if err := hostdefinitions.Materialize(ctx, filepath.Join(root, buildinfo.HomeLeaf()), items); err != nil {
		return catalogReading{}, err
	}
	if len(probe.Items) > 0 {
		probe.Catalog = importCatalogKeys(items)
	}
	return runImportCatalogProbe(ctx, root, probe)
}

// configureHostImport reads the archived definitions and obtains the decisions.
// It holds no destination or catalog lock while the person reviews the choices.
func configureHostImport(cmd *cobra.Command, name, scratch string, manifest spacearchive.Manifest, seed *controller.StoreBundle, part *os.File) (*hostSpaceImport, error) {
	request := &hostSpaceImport{}
	incoming, err := hostdefinitions.Read(cmd.Context(), part)
	if err != nil {
		return nil, err
	}
	request.incoming = incoming
	request.root, err = hostdefinitions.CanonicalRoot()
	if err != nil {
		return nil, err
	}
	request.scope, err = importScope(cmd, name, manifest)
	if err != nil {
		return nil, err
	}
	preview, _ := cmd.Flags().GetBool("preview")
	planPath, _ := cmd.Flags().GetString("host-plan")
	if planPath != "" {
		raw, err := os.ReadFile(planPath)
		if err != nil {
			return nil, err
		}
		if err := hostdefinitions.Decode(raw, &request.plan); err != nil {
			return nil, fmt.Errorf("invalid host import plan: %w", err)
		}
		if !preview {
			return request, nil
		}
	}
	if !preview && privateImportTerminal(cmd) {
		resumed, err := request.offerResume(cmd, name)
		if err != nil {
			return nil, err
		}
		if resumed {
			return request, nil
		}
	}
	if len(incoming.Items) == 0 && !preview {
		return nil, nil
	}

	request.local, err = localHostDefinitions(cmd.Context(), request.root)
	if err != nil {
		return nil, err
	}
	review, err := hostdefinitions.Compare(incoming, request.local, request.scope)
	if err != nil {
		return nil, err
	}
	if !preview && !privateImportTerminal(cmd) {
		allMatched := true
		for _, decision := range review.Plan.Decisions {
			allMatched = allMatched && decision.Choice == hostdefinitions.KeepMine
		}
		if allMatched {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Host definitions match the destination catalog. Keeping local definitions.")
			return nil, nil
		}
	}
	source, err := inspectImportSnapshot(cmd.Context(), scratch, incoming.Items, catalogProbe{Boxes: seed.Boxes, Items: importCatalogKeys(incoming.Items)})
	if err != nil {
		return nil, err
	}
	local, err := inspectImportSnapshot(cmd.Context(), scratch, request.local.Items, catalogProbe{Boxes: seed.Boxes})
	if err != nil {
		return nil, err
	}
	result := hostImportReview{Review: review, Definitions: source.Items, Archive: source.Boxes, Local: local.Boxes}
	result.Consumers, result.UninspectedSpaces, err = hostImportConsumers(cmd.Context(), review.Items)
	if err != nil {
		return nil, err
	}
	if preview {
		if planPath != "" {
			items, _, err := hostdefinitions.Select(review, request.plan, incoming, request.local)
			if err != nil {
				return nil, asUserError(err)
			}
			selected, err := inspectImportSnapshot(cmd.Context(), scratch, items, catalogProbe{Boxes: seed.Boxes, Items: importPublicationKeys(request.plan)})
			if err != nil {
				return nil, err
			}
			result.Plan = request.plan
			result.Selected = selected.Boxes
			if err := importCatalogProblems(selected); err != nil {
				result.Problems = err.Error()
			}
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return nil, enc.Encode(result)
		}
		printHostImportReview(cmd.OutOrStdout(), result)
		return nil, nil
	}

	resumeSteps := suspendCLISteps()
	defer resumeSteps()
	printHostImportReview(cmd.OutOrStdout(), result)
	if !privateImportTerminal(cmd) {
		return nil, asUserError(errors.New("host definitions need explicit choices; use --preview --json to prepare a --host-plan file"))
	}
	request.plan, err = readInteractiveImportPlan(cmd, scratch, request, result, seed)
	if err != nil {
		return nil, err
	}
	return request, nil
}

// offerResume gives the person the recorded choices before a fresh comparison.
// Preparation reopens the exact receipt and validates it under the locks.
func (h *hostSpaceImport) offerResume(cmd *cobra.Command, name string) (bool, error) {
	receipt, err := hostdefinitions.LoadReceipt(h.root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !receipt.Pending() {
		return false, nil
	}
	plan, err := receipt.ResumePlan(h.scope)
	if err != nil {
		return false, asUserError(err)
	}
	resumeSteps := suspendCLISteps()
	defer resumeSteps()
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "Pending host import for %s · previously approved choices\n", name)
	for _, decision := range plan.Decisions {
		_, _ = fmt.Fprintf(out, "  %s: %s\n", quoteImportLine(decision.String()), quoteImportLine(string(decision.Choice)))
	}
	accepted, err := readImportConfirmation(cmd, bufio.NewReader(cmd.InOrStdin()), "Resume this host import with the recorded choices? [y/N]: ")
	if err != nil {
		return false, err
	}
	if !accepted {
		return false, asUserError(errors.New("import canceled"))
	}
	h.plan, h.resumeID = plan, receipt.ID
	return true, nil
}

func hostImportConsumers(ctx context.Context, items []hostdefinitions.Comparison) (map[string][]string, []string, error) {
	conflicts := map[hostdefinitions.Key]bool{}
	for _, item := range items {
		if slices.Contains(item.Choices, hostdefinitions.Replace) {
			conflicts[item.Key] = true
		}
	}
	consumers := map[string][]string{}
	if len(conflicts) == 0 {
		return consumers, nil, nil
	}
	names, err := spaceconfig.ListStrict()
	if err != nil {
		return nil, nil, err
	}
	var uninspected []string
	for _, name := range names {
		scan, cancel := context.WithTimeout(ctx, time.Minute)
		boot, err := checkControllerSpace(scan, name)
		var view []controllerBoxView
		if err == nil {
			err = controllerJSON(scan, boot, "box.inventory", nil, nil, &view, io.Discard)
		}
		cancel()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err != nil {
			uninspected = append(uninspected, name)
			continue
		}
		uncertain := false
		for _, box := range view {
			if box.Config == nil {
				continue
			}
			reading := inspectImportBox(box.Config)
			uncertain = uncertain || reading.Problem != ""
			for _, key := range reading.Requires {
				if conflicts[key] {
					consumers[key.String()] = append(consumers[key.String()], name+"/"+box.Config.Name)
				}
			}
		}
		if uncertain {
			uninspected = append(uninspected, name)
		}
	}
	return consumers, uninspected, nil
}

func printHostImportReview(out io.Writer, review hostImportReview) {
	_, _ = fmt.Fprintf(out, "Host definitions · review %s\n", review.Plan.ReviewSHA256)
	counts := map[string]int{}
	for _, item := range review.Items {
		counts[item.Kind]++
	}
	for _, kind := range slices.Sorted(maps.Keys(counts)) {
		_, _ = fmt.Fprintf(out, "%s · %d\n", kind, counts[kind])
	}
	for _, item := range review.Items {
		local := item.Local
		if local == "" {
			local = "absent"
		}
		_, _ = fmt.Fprintf(out, "  %s  incoming %s  local %s  %v\n", item.Key, item.Incoming, local, item.Choices)
		for _, dep := range review.Definitions[item.String()].Requires {
			_, _ = fmt.Fprintf(out, "    requires %s\n", dep)
		}
		if problem := review.Definitions[item.String()].Problem; problem != "" {
			_, _ = fmt.Fprintf(out, "    %s\n", problem)
		}
		if consumers := review.Consumers[item.String()]; len(consumers) != 0 {
			_, _ = fmt.Fprintf(out, "    Replace affects %s\n", strings.Join(consumers, ", "))
		}
	}
	if len(review.UninspectedSpaces) != 0 {
		_, _ = fmt.Fprintf(out, "Uninspected spaces · %s\n", strings.Join(review.UninspectedSpaces, ", "))
	}
	if review.BuiltinsMayDiffer {
		_, _ = fmt.Fprintln(out, "Source built-ins may differ. The comparison uses the installed build's built-ins.")
	}
	printImportPolicies(out, review.Archive, review.Local, "Local")
	if review.Selected != nil {
		printImportPolicies(out, review.Archive, review.Selected, "Selected")
	}
	if review.Problems != "" {
		_, _ = fmt.Fprintln(out, review.Problems)
	}
}

func printImportPolicies(out io.Writer, from, to map[string]catalogBoxReading, heading string) {
	for _, name := range slices.Sorted(maps.Keys(to)) {
		a, b := from[name], to[name]
		switch {
		case a.Policy == "" || b.Policy == "":
			_, _ = fmt.Fprintf(out, "  Box %s · policy comparison unavailable\n", name)
			if b.Problem != "" {
				_, _ = fmt.Fprintf(out, "    %s · %s\n", heading, b.Problem)
			}
		case a.Policy == b.Policy:
			_, _ = fmt.Fprintf(out, "  Box %s · same effective policy\n", name)
		default:
			_, _ = fmt.Fprintf(out, "  Box %s · policy differs\n", name)
			_, _ = fmt.Fprintln(out, "    Archive policy")
			printPolicyLines(out, a.Policy)
			_, _ = fmt.Fprintf(out, "    %s policy\n", heading)
			printPolicyLines(out, b.Policy)
		}
	}
}

func printPolicyLines(out io.Writer, policy string) {
	for _, line := range strings.Split(strings.TrimSuffix(policy, "\n"), "\n") {
		// In particular, prevent archive-supplied control characters from
		// becoming terminal instructions.
		_, _ = fmt.Fprintf(out, "      %s\n", quoteImportLine(line))
	}
}

func privateImportTerminal(cmd *cobra.Command) bool {
	in, inputFile := cmd.InOrStdin().(*os.File)
	out, outputFile := cmd.OutOrStdout().(*os.File)
	return inputFile && outputFile && term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(out.Fd()))
}

func quoteImportLine(line string) string {
	escaped := strconv.QuoteToGraphic(line)
	return escaped[1 : len(escaped)-1]
}

func readInteractiveImportPlan(cmd *cobra.Command, scratch string, request *hostSpaceImport, review hostImportReview, seed *controller.StoreBundle) (hostdefinitions.Plan, error) {
	plan := review.Plan
	plan.Decisions = slices.Clone(plan.Decisions)
	reader := bufio.NewReader(cmd.InOrStdin())
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintln(out, "Enter KIND/NAME CHOICE, KIND CHOICE for that group, diff KIND/NAME, apply, or cancel.")
	for {
		if err := cmd.Context().Err(); err != nil {
			return hostdefinitions.Plan{}, err
		}
		_, _ = fmt.Fprint(out, "import review> ")
		line, err := readImportLine(cmd.Context(), reader)
		if err != nil {
			return hostdefinitions.Plan{}, err
		}
		args := strings.Fields(line)
		if len(args) == 1 && args[0] == "cancel" {
			return hostdefinitions.Plan{}, asUserError(errors.New("import canceled"))
		}
		if len(args) == 1 && args[0] == "apply" {
			items, _, err := hostdefinitions.Select(review.Review, plan, request.incoming, request.local)
			if err != nil {
				_, _ = fmt.Fprintln(out, err)
				continue
			}
			reading, err := inspectImportSnapshot(cmd.Context(), scratch, items, catalogProbe{Boxes: seed.Boxes, Items: importPublicationKeys(plan)})
			if err != nil {
				return hostdefinitions.Plan{}, err
			}
			printImportPolicies(out, review.Archive, reading.Boxes, "Selected")
			if err := importCatalogProblems(reading); err != nil {
				_, _ = fmt.Fprintln(out, err)
				continue
			}
			accepted, err := readImportConfirmation(cmd, reader, "Apply these choices and restore the space? [y/N]: ")
			if err != nil {
				return hostdefinitions.Plan{}, err
			}
			if accepted {
				return plan, nil
			}
			continue
		}
		if len(args) == 2 && args[0] == "diff" {
			printHostDefinitionDiff(out, args[1], request.local.Items, request.incoming.Items)
			continue
		}
		found := false
		if len(args) == 2 {
			choice := hostdefinitions.Choice(args[1])
			for i, item := range review.Items {
				if (args[0] == item.String() || args[0] == item.Kind) && slices.Contains(item.Choices, choice) {
					plan.Decisions[i].Choice = choice
					found = true
				}
			}
		}
		if !found {
			_, _ = fmt.Fprintln(out, "Use a listed kind or definition and one of its listed choices.")
		}
	}
}

func readImportConfirmation(cmd *cobra.Command, reader *bufio.Reader, prompt string) (bool, error) {
	_, _ = fmt.Fprint(cmd.OutOrStdout(), prompt)
	answer, err := readImportLine(cmd.Context(), reader)
	word := strings.ToLower(strings.TrimSpace(answer))
	return word == "y" || word == "yes", err
}

func readImportLine(ctx context.Context, reader *bufio.Reader) (string, error) {
	return awaitLine(ctx, func() (string, error) { return reader.ReadString('\n') })
}

func printHostDefinitionDiff(out io.Writer, key string, local, incoming []hostdefinitions.Item) {
	for _, side := range []struct {
		title string
		items []hostdefinitions.Item
	}{{"--- local", local}, {"+++ incoming", incoming}} {
		_, _ = fmt.Fprintln(out, side.title)
		for _, item := range side.items {
			if item.String() != key {
				continue
			}
			for _, f := range item.Files {
				_, _ = fmt.Fprintf(out, "%s\n", f.Name)
				printPolicyLines(out, string(f.Data))
			}
		}
	}
}

func importCatalogProblems(inspected catalogReading) error {
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(inspected.Items)) {
		if problem := inspected.Items[name].Problem; problem != "" {
			problems = append(problems, fmt.Errorf("%s: %s", name, problem))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(inspected.Boxes)) {
		if problem := inspected.Boxes[name].Problem; problem != "" {
			problems = append(problems, fmt.Errorf("box %s: %s", name, problem))
		}
	}
	return errors.Join(problems...)
}

// The prospective catalog includes all retained definitions for resolution.
// Only publications and their dependencies need independent item validation.
func importPublicationKeys(plan hostdefinitions.Plan) []hostdefinitions.Key {
	var keys []hostdefinitions.Key
	for _, decision := range plan.Decisions {
		if decision.Choice == hostdefinitions.Add || decision.Choice == hostdefinitions.Replace {
			keys = append(keys, decision.Key)
		}
	}
	return keys
}

func (h *hostSpaceImport) prepare(cmd *cobra.Command, lock *hostcatalog.Lock, name, scratch string, manifest spacearchive.Manifest, seed *controller.StoreBundle, notices map[string]string) (*spaceconfig.Bootstrap, *hostdefinitions.Receipt, error) {
	local, err := localHostDefinitions(cmd.Context(), lock.Root())
	if err != nil {
		return nil, nil, err
	}
	receipt, err := hostdefinitions.LoadReceipt(lock.Root(), name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	if receipt != nil && !receipt.Pending() {
		receipt = nil
	}
	if h.resumeID != "" && (receipt == nil || receipt.ID != h.resumeID) {
		return nil, nil, asUserError(errors.New("host import receipt changed after confirmation; run the import again"))
	}
	var items []hostdefinitions.Item
	var changes []hostdefinitions.Change
	diskID := ""
	if receipt == nil {
		review, err := hostdefinitions.Compare(h.incoming, local, h.scope)
		if err != nil {
			return nil, nil, err
		}
		items, changes, err = hostdefinitions.Select(review, h.plan, h.incoming, local)
		if err != nil {
			return nil, nil, err
		}
	} else {
		diskID = receipt.DiskID
		items, err = receipt.Prospect(lock, h.plan, h.scope, h.incoming, local)
		if err != nil {
			return nil, receipt, err
		}
	}
	options := importPreparation{
		diskID: diskID,
		checkCatalog: func(space *spaceconfig.Config) error {
			result, err := inspectImportSnapshot(cmd.Context(), scratch, items, catalogProbe{
				Boxes: seed.Boxes, Items: importPublicationKeys(h.plan), Space: space, Resolve: true,
			})
			if err != nil {
				return err
			}
			if err := importCatalogProblems(result); err != nil {
				return err
			}
			for name, reading := range result.Boxes {
				if reading.ModelNotice != "" {
					notices[name] = reading.ModelNotice
				}
			}
			seed.Boxes = result.Resolved
			return nil
		},
	}
	boot, err := prepareImportedSpaceWith(cmd, name, manifest, seed, options)
	if err != nil {
		return nil, receipt, err
	}
	if receipt == nil {
		receipt, err = hostdefinitions.Begin(cmd.Context(), lock, name, boot.DiskID, h.scope, h.plan, local, changes)
		if err != nil {
			return nil, nil, err
		}
	}
	err = receipt.Apply(cmd.Context(), lock, cmd.OutOrStdout())
	return boot, receipt, err
}

func abandonHostImport(cmd *cobra.Command, name, choice string) error {
	release, err := lockHostLifecycle(cmd, name)
	if err != nil {
		return err
	}
	defer release()
	if exists, err := spaceconfig.Exists(name); err != nil {
		return err
	} else if exists {
		return asUserError(errors.New("destination has native state; use space start to resume it or space destroy to discard it before abandoning the host import"))
	}
	if _, found, err := findSpaceInstance(cmd.Context(), name); err != nil {
		return err
	} else if found {
		return asUserError(errors.New("destination has a VM; discard its native state explicitly before abandoning the host import"))
	}
	root, err := hostdefinitions.CanonicalRoot()
	if err != nil {
		return err
	}
	lock, err := hostcatalog.Acquire(cmd.Context(), root)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	receipt, err := hostdefinitions.LoadReceipt(lock.Root(), name)
	if errors.Is(err, fs.ErrNotExist) {
		return asUserError(errors.New("no pending host import for " + name))
	}
	if err != nil {
		return err
	}
	if err := receipt.Abandon(cmd.Context(), lock, choice, cmd.OutOrStdout()); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Host import receipt", receipt.Path(lock.Root()))
	return nil
}

func validateImportDestination(cmd *cobra.Command, name string) error {
	if exists, err := spaceconfig.Exists(name); err != nil {
		return err
	} else if exists {
		return errors.New("import destination space already exists")
	}
	backend, _ := cmd.Flags().GetString("backend")
	if err := vmhost.ValidateNewInstancePaths(backend, name); err != nil {
		return asUserError(err)
	}
	if _, found, err := vmhost.New().LookupBackend(cmd.Context(), name, backend); err != nil {
		return err
	} else if found {
		return errors.New("import destination has an orphan VM")
	}
	return nil
}

// completeHostImport only closes the receipt belonging to this native disk.
// This can also run after the ordinary space-start recovery path.
func completeHostImport(ctx context.Context, root string, boot *spaceconfig.Bootstrap) error {
	receipt, err := hostdefinitions.LoadReceipt(root, boot.Name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !receipt.Pending() || receipt.DiskID != boot.DiskID {
		return nil
	}
	lock, err := hostcatalog.Acquire(ctx, root)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	receipt, err = hostdefinitions.LoadReceipt(lock.Root(), boot.Name)
	if err != nil {
		return err
	}
	if receipt.Pending() && receipt.DiskID == boot.DiskID {
		return receipt.Complete(lock)
	}
	return nil
}
