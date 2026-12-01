// fi-fhir is a healthcare integration CLI that transforms legacy formats
// (HL7v2, flatfiles, EDI) into semantic events and FHIR resources.
// Includes LLM-powered features: clinical extraction, quality analysis, and workflow generation.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.temporal.io/sdk/client"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/api/graphql"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/api/graphql/resolvers"
	graphqlstore "gitlab.flexinfer.ai/libs/fi-fhir/internal/api/graphql/store"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/fhir/subscription"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/connection"
	integrationdelivery "gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/delivery"
	integrationdestination "gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/destination"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/lifecycle"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/lifecycle/authoring"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/mllp"
	operatorplane "gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/operator"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/processor"
	integrationretention "gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/retention"
	integrationsession "gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/session"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/llm/explain"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/llm/extract"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/llm/quality"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/observability"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/parser/cda"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/parser/csv"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/parser/edi"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/parser/edi/companion"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/parser/edi/companion/builtin"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/parser/hl7v2"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/terminology/autoroute"
	termworkflow "gitlab.flexinfer.ai/libs/fi-fhir/internal/terminology/workflow"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/workflow"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/config"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
	fhirpkg "gitlab.flexinfer.ai/libs/fi-fhir/pkg/fhir"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/llm"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/llm/copilot"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/profile"
	termdb "gitlab.flexinfer.ai/libs/fi-fhir/pkg/terminology/db"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/terminology/semantic"
)

// version is the build stamp, overridden at link time
// (`-ldflags "-X main.version=..."`, see Makefile:400 and .gitlab-ci.yml:498).
// The default is deliberately not a release-looking number: an unstamped build
// is a development build and should say so.
//
// It is NOT the compatibility boundary. There are no git tags in this
// repository, and a commit SHA says nothing about which database schema a
// process can run against. `fi-fhir version` therefore also prints the seven
// migration ledger versions, which do — see schema_versions.go and
// `.loom/40-decisions.md` (2026-08-09, "What one version means").
var version = "0.0.0-dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "parse":
		if err := runParse(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "companion":
		if err := runCompanion(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "validate":
		if err := runValidate(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "profile":
		if err := runProfile(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "fhir":
		if err := runFHIR(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "workflow":
		if err := runWorkflow(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "config":
		if err := runConfig(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "subscription":
		if err := runSubscription(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "serve":
		if err := runServe(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "delivery":
		if err := runDelivery(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "lifecycle":
		if err := runLifecycle(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "eventstore":
		if err := runEventStore(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "projection":
		if err := runProjection(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "terminology":
		if err := runTerminology(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "storage":
		if err := runStorage(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "etl":
		if err := runETL(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "llm":
		if err := runLLM(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "version", "--version", "-v":
		printVersion(os.Stdout, version)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`fi-fhir - Healthcare Integration CLI

Transform legacy healthcare formats into semantic events and FHIR resources.

Usage:
  fi-fhir <command> [arguments]

Commands:
  parse        Parse a healthcare message and output semantic event JSON
  companion    List/show/validate EDI companion guides
  validate     Validate Source Profile YAML files or messages
  profile      Infer and lint Source Profiles from samples
  fhir         Validate FHIR JSON resources and bundles
  workflow     Run events through workflow routing and actions
  config       Manage application configuration
  subscription Manage FHIR subscriptions for bidirectional integration
  serve        Start the GraphQL API server
  delivery     Inspect help or replay/resubmit a durable dead letter
  lifecycle    Seed a batch integration definition into the lifecycle catalog
  eventstore   Manage event store (init, stats, streams, read)
  projection   Manage projections (list, status, run, rebuild)
  terminology  Manage terminology database (init, load, status, crosswalk)
  storage      Manage object storage (test, ls, get, put, rm)
  etl          ETL pipeline for terminology data (sync, fetch, status)
  llm          LLM tools and utilities (eval)
  version      Show version information
  help         Show this help message

Examples:
  # Parse an HL7v2 message file
  fi-fhir parse --format hl7v2 message.hl7

  # Parse from stdin
  cat message.hl7 | fi-fhir parse --format hl7v2 -

  # Parse with source identifier
  fi-fhir parse --format hl7v2 --source "lab_interface_a" message.hl7

  # Validate a Source Profile
  fi-fhir validate --profile profiles/lab_interface.yaml

  # Infer a Source Profile skeleton from HL7v2 samples
  fi-fhir profile infer --id epic_adt --name "Epic ADT Feed" testdata/adt_a01_sample.hl7

  # Validate a FHIR JSON resource or Bundle
  fi-fhir fhir validate --mode us-core patient.json

  # List built-in EDI companion guides
  fi-fhir companion list

  # Run workflow on events
  fi-fhir workflow run --config workflow.yaml events.json

  # Initialize event store and run projections
  fi-fhir eventstore init --db "$DATABASE_URL"
  fi-fhir projection run --db "$DATABASE_URL"

For more information, visit: https://gitlab.flexinfer.ai/libs/fi-fhir`)
}

func runProfile(args []string) error {
	if len(args) == 0 {
		printProfileUsage()
		return nil
	}

	switch args[0] {
	case "infer":
		return runProfileInfer(args[1:])
	case "lint":
		return runProfileLint(args[1:])
	case "help", "--help", "-h":
		printProfileUsage()
		return nil
	default:
		return fmt.Errorf("unknown profile subcommand: %s (use `fi-fhir profile --help`)", args[0])
	}
}

func runFHIR(args []string) error {
	if len(args) == 0 {
		printFHIRUsage()
		return nil
	}

	switch args[0] {
	case "validate":
		return runFHIRValidate(args[1:])
	case "help", "--help", "-h":
		printFHIRUsage()
		return nil
	default:
		return fmt.Errorf("unknown fhir subcommand: %s (use `fi-fhir fhir --help`)", args[0])
	}
}

func runFHIRValidate(args []string) error {
	var (
		mode    = "us-core"
		jsonOut = false
		strict  = true
		input   = ""
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--mode":
			if i+1 >= len(args) {
				return fmt.Errorf("--mode requires a value")
			}
			i++
			mode = args[i]
		case "--json":
			jsonOut = true
		case "--strict":
			strict = true
		case "--allow-warnings":
			strict = false
		case "--help", "-h":
			printFHIRValidateUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			if input == "" {
				input = args[i]
			} else {
				return fmt.Errorf("unexpected argument: %s", args[i])
			}
		}
	}

	// Reject an unknown --mode before reading a byte of input.
	//
	// Until Slice 5.1a this flag was passed through unvalidated and the checker
	// compared it byte-exactly against "us-core", so `--mode US-Core` printed
	// "FHIR validation passed" and exited 0 on a resource that `--mode us-core`
	// rejects. A typo in a deployment's flag turned conformance checking off.
	parsedMode, err := fhirpkg.ParseValidationMode(mode)
	if err != nil {
		return err
	}
	mode = string(parsedMode)

	if input == "" {
		return fmt.Errorf("no input specified (pass a JSON file path or '-' for stdin)")
	}

	var data []byte
	if input == "-" {
		var err error
		data, err = io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("failed to read stdin: %w", err)
		}
	} else {
		var err error
		data, err = os.ReadFile(input)
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", input, err)
		}
	}

	outcome, err := fhirpkg.ValidateJSON(data, fhirpkg.ValidationOptions{Mode: mode})
	if err != nil {
		return err
	}

	hasErrors := false
	hasWarnings := false
	for _, iss := range outcome.Issue {
		switch iss.Severity {
		case "error", "fatal":
			hasErrors = true
		case "warning":
			hasWarnings = true
		}
	}

	if jsonOut {
		b, err := json.MarshalIndent(outcome, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal OperationOutcome: %w", err)
		}
		fmt.Println(string(b))
	} else {
		if hasErrors {
			fmt.Printf("FHIR validation failed (%d issue(s)).\n", len(outcome.Issue))
		} else if hasWarnings {
			fmt.Printf("FHIR validation warnings (%d issue(s)).\n", len(outcome.Issue))
		} else {
			fmt.Printf("FHIR validation passed.\n")
		}
		for _, iss := range outcome.Issue {
			loc := ""
			if len(iss.Location) > 0 {
				loc = " (" + strings.Join(iss.Location, ", ") + ")"
			}
			fmt.Printf("  - %s %s: %s%s\n", strings.ToUpper(iss.Severity), iss.Code, iss.Diagnostics, loc)
		}
	}

	if hasErrors || (strict && hasWarnings) {
		return fmt.Errorf("fhir validation failed")
	}
	return nil
}

func printFHIRUsage() {
	fmt.Println(`fi-fhir fhir - FHIR utilities

Usage:
  fi-fhir fhir <subcommand> [options]

Subcommands:
  validate   Validate a FHIR JSON resource/Bundle

Run:
  fi-fhir fhir <subcommand> --help`)
}

func printFHIRValidateUsage() {
	fmt.Println(`fi-fhir fhir validate - Validate FHIR JSON

Usage:
  fi-fhir fhir validate [options] <file|'-'>

Options:
      --mode <mode>   Validation mode: us-core (default) or none.
                      Case-insensitive; any other value is rejected rather
                      than silently disabling conformance checks.
      --json          Print OperationOutcome JSON to stdout
      --strict        Treat warnings as errors (default)
      --allow-warnings
                     Do not fail validation on warnings
  -h, --help          Show this help message

Examples:
  fi-fhir fhir validate --mode us-core patient.json
  cat bundle.json | fi-fhir fhir validate --json -`)
}

func runProfileInfer(args []string) error {
	var (
		format   = "hl7v2"
		id       = ""
		name     = ""
		ver      = ""
		timezone = ""
		outPath  = ""
		verbose  = false
		maxFiles = 200
		inputs   []string
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--format", "-f":
			if i+1 >= len(args) {
				return fmt.Errorf("--format requires a value")
			}
			i++
			format = args[i]
		case "--id":
			if i+1 >= len(args) {
				return fmt.Errorf("--id requires a value")
			}
			i++
			id = args[i]
		case "--name":
			if i+1 >= len(args) {
				return fmt.Errorf("--name requires a value")
			}
			i++
			name = args[i]
		case "--version":
			if i+1 >= len(args) {
				return fmt.Errorf("--version requires a value")
			}
			i++
			ver = args[i]
		case "--timezone":
			if i+1 >= len(args) {
				return fmt.Errorf("--timezone requires a value")
			}
			i++
			timezone = args[i]
		case "--out", "-o":
			if i+1 >= len(args) {
				return fmt.Errorf("--out requires a value")
			}
			i++
			outPath = args[i]
		case "--verbose", "-v":
			verbose = true
		case "--max-files":
			if i+1 >= len(args) {
				return fmt.Errorf("--max-files requires a value")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return fmt.Errorf("--max-files must be a positive integer")
			}
			maxFiles = n
		case "--help", "-h":
			printProfileInferUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			inputs = append(inputs, args[i])
		}
	}

	if len(inputs) == 0 {
		return fmt.Errorf("no samples provided (pass one or more HL7v2 files/directories)")
	}

	switch format {
	case "hl7v2", "hl7":
		var (
			paths     []string
			useStdin  bool
			samples   []string
			inputUsed []string
		)
		for _, in := range inputs {
			if in == "-" {
				useStdin = true
				continue
			}
			paths = append(paths, in)
		}

		if len(paths) > 0 {
			var err error
			samples, inputUsed, err = profile.ReadHL7v2Samples(paths, profile.ReadHL7v2SamplesOptions{
				MaxFiles: maxFiles,
			})
			if err != nil {
				return err
			}
		}

		if useStdin {
			data, err := io.ReadAll(os.Stdin)
			if err != nil {
				return fmt.Errorf("failed to read stdin: %w", err)
			}
			s := strings.TrimSpace(string(data))
			if s == "" {
				return fmt.Errorf("stdin sample is empty")
			}
			samples = append(samples, s)
			inputUsed = append(inputUsed, "-")
		}

		p, report, err := profile.InferHL7v2ProfileFromSamples(samples, inputUsed, profile.InferHL7v2Options{
			ID:       id,
			Name:     name,
			Version:  ver,
			Timezone: timezone,
		})
		if err != nil {
			return err
		}

		yamlBytes, err := profile.MarshalYAML(p)
		if err != nil {
			return err
		}

		if outPath != "" {
			if err := os.WriteFile(outPath, yamlBytes, 0600); err != nil {
				return fmt.Errorf("failed to write %s: %w", outPath, err)
			}
		} else {
			fmt.Print(string(yamlBytes))
		}

		if verbose && report != nil && report.Stats != nil {
			stats := report.Stats
			fmt.Fprintf(os.Stderr, "Inferred from %d sample(s)\n", stats.MessageCount)
			if v, _ := profileMostCommon(stats.Versions); v != "" {
				fmt.Fprintf(os.Stderr, "  HL7v2 version: %s\n", v)
			}
			if mt, _ := profileMostCommon(stats.MessageTypes); mt != "" {
				fmt.Fprintf(os.Stderr, "  Common message type: %s\n", mt)
			}
			if len(stats.ZSegments) > 0 {
				fmt.Fprintf(os.Stderr, "  Z-segments: %d\n", len(stats.ZSegments))
			}
		}

		return nil
	default:
		return fmt.Errorf("unsupported format for infer: %s (expected hl7v2)", format)
	}
}

func runProfileLint(args []string) error {
	var (
		profilePath = ""
		format      = "hl7v2"
		samplesPath = ""
		jsonOut     = false
		strict      = true
		verbose     = false
		maxFiles    = 200
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--profile", "-p":
			if i+1 >= len(args) {
				return fmt.Errorf("--profile requires a value")
			}
			i++
			profilePath = args[i]
		case "--samples":
			if i+1 >= len(args) {
				return fmt.Errorf("--samples requires a value")
			}
			i++
			samplesPath = args[i]
		case "--format", "-f":
			if i+1 >= len(args) {
				return fmt.Errorf("--format requires a value")
			}
			i++
			format = args[i]
		case "--json":
			jsonOut = true
		case "--strict":
			strict = true
		case "--allow-warnings":
			strict = false
		case "--verbose", "-v":
			verbose = true
		case "--max-files":
			if i+1 >= len(args) {
				return fmt.Errorf("--max-files requires a value")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return fmt.Errorf("--max-files must be a positive integer")
			}
			maxFiles = n
		case "--help", "-h":
			printProfileLintUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			if profilePath == "" {
				profilePath = args[i]
			} else {
				return fmt.Errorf("unexpected argument: %s", args[i])
			}
		}
	}

	if profilePath == "" {
		return fmt.Errorf("no profile specified. Use --profile <file>")
	}

	var (
		samples     []string
		sampleFiles []string
	)
	if samplesPath == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("failed to read stdin: %w", err)
		}
		s := strings.TrimSpace(string(data))
		if s == "" {
			return fmt.Errorf("stdin sample is empty")
		}
		samples = []string{s}
		sampleFiles = []string{"-"}
		samplesPath = ""
	}

	report, err := profile.LintProfileFile(profilePath, profile.LintOptions{
		Format:      format,
		SamplesPath: samplesPath,
		Verbose:     verbose,
		Samples:     samples,
		SampleFiles: sampleFiles,
		MaxFiles:    maxFiles,
	})
	if err != nil {
		return err
	}

	// When sample data is provided, also parse it with the profile to surface any parse warnings/errors.
	if samplesPath != "" || len(samples) > 0 {
		parseErrors, parseWarnings, err := lintHL7v2Samples(profilePath, samplesPath, samples, sampleFiles)
		if err != nil {
			return err
		}
		report.Errors = append(report.Errors, parseErrors...)
		report.Warnings = append(report.Warnings, parseWarnings...)
		sort.Strings(report.Errors)
		sort.Strings(report.Warnings)
	}

	if verbose && report.SampleStats != nil {
		stats := report.SampleStats
		fmt.Fprintf(os.Stderr, "Sample stats (%d message(s)):\n", stats.MessageCount)
		if v, _ := profileMostCommon(stats.Versions); v != "" {
			fmt.Fprintf(os.Stderr, "  MSH-12 version: %s\n", v)
		}
		if mt, _ := profileMostCommon(stats.MessageTypes); mt != "" {
			fmt.Fprintf(os.Stderr, "  MSH-9 message type: %s\n", mt)
		}
		if len(stats.ZSegments) > 0 {
			fmt.Fprintf(os.Stderr, "  Z-segments: %d\n", len(stats.ZSegments))
		}
	}

	if len(report.Errors) > 0 {
		if !jsonOut {
			fmt.Fprintf(os.Stderr, "Lint failed with %d error(s):\n", len(report.Errors))
			for _, e := range report.Errors {
				fmt.Fprintf(os.Stderr, "  - %s\n", e)
			}
		}
		if jsonOut {
			printProfileLintJSON(profilePath, format, report, strict)
		}
		return fmt.Errorf("profile lint failed")
	}

	if len(report.Warnings) > 0 {
		if !jsonOut {
			fmt.Fprintf(os.Stderr, "Lint warnings (%d):\n", len(report.Warnings))
			for _, w := range report.Warnings {
				fmt.Fprintf(os.Stderr, "  - %s\n", w)
			}
		}
		if strict {
			if jsonOut {
				printProfileLintJSON(profilePath, format, report, strict)
			}
			return fmt.Errorf("profile lint failed (warnings treated as errors)")
		}
	}

	if jsonOut {
		printProfileLintJSON(profilePath, format, report, strict)
	} else {
		fmt.Printf("Profile %s passed lint.\n", profilePath)
	}
	return nil
}

type profileLintJSONSampleStats struct {
	MessageCount int            `json:"message_count"`
	Versions     map[string]int `json:"versions,omitempty"`
	CharSets     map[string]int `json:"charsets,omitempty"`
	MessageTypes map[string]int `json:"message_types,omitempty"`
	ZSegments    map[string]int `json:"z_segments,omitempty"`
	HasLF        bool           `json:"has_lf,omitempty"`
	HasCR        bool           `json:"has_cr,omitempty"`
}

type profileLintJSONOutput struct {
	Profile string `json:"profile"`
	Format  string `json:"format,omitempty"`
	OK      bool   `json:"ok"`

	Errors   []string `json:"errors,omitempty"`
	Warnings []string `json:"warnings,omitempty"`

	SampleFiles []string                    `json:"sample_files,omitempty"`
	SampleStats *profileLintJSONSampleStats `json:"sample_stats,omitempty"`
}

func printProfileLintJSON(profilePath, format string, report *profile.LintReport, strict bool) {
	out := profileLintJSONOutput{
		Profile: profilePath,
		Format:  format,
	}
	if report != nil {
		out.Errors = report.Errors
		out.Warnings = report.Warnings
		out.SampleFiles = report.SampleFiles
		if report.SampleStats != nil {
			out.SampleStats = &profileLintJSONSampleStats{
				MessageCount: report.SampleStats.MessageCount,
				Versions:     report.SampleStats.Versions,
				CharSets:     report.SampleStats.CharSets,
				MessageTypes: report.SampleStats.MessageTypes,
				ZSegments:    report.SampleStats.ZSegments,
				HasLF:        report.SampleStats.HasLF,
				HasCR:        report.SampleStats.HasCR,
			}
		}
	}

	out.OK = len(out.Errors) == 0 && (!strict || len(out.Warnings) == 0)

	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to marshal JSON: %v\n", err)
		return
	}
	fmt.Println(string(b))
}

func lintHL7v2Samples(profilePath, samplesPath string, stdinSamples, stdinSampleFiles []string) ([]string, []string, error) {
	var (
		samples     []string
		sampleFiles []string
	)

	if samplesPath != "" {
		var err error
		samples, sampleFiles, err = profile.ReadHL7v2Samples([]string{samplesPath}, profile.ReadHL7v2SamplesOptions{})
		if err != nil {
			return nil, nil, err
		}
	} else {
		samples = stdinSamples
		sampleFiles = stdinSampleFiles
	}

	if len(samples) == 0 {
		return nil, nil, nil
	}

	reg := profile.NewRegistry()
	p, err := reg.LoadFromFile(profilePath)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load profile: %w", err)
	}

	parser := hl7v2.NewParser("profile_lint", hl7v2.ParserConfig{})
	parser.SetProfile(p)

	var errs []string
	var warns []string

	for i, raw := range samples {
		src := fmt.Sprintf("sample[%d]", i)
		if i < len(sampleFiles) && sampleFiles[i] != "" {
			src = sampleFiles[i]
		}

		res, parseErr := parser.ParseWithResult(raw)
		if parseErr != nil {
			errs = append(errs, fmt.Sprintf("%s: parse error: %v", src, parseErr))
			continue
		}
		for _, w := range res.Warnings {
			msg := fmt.Sprintf("%s: [%s] %s: %s (at %s)", src, w.Phase, w.Code, w.Message, w.Path)
			if w.Severity == "error" {
				errs = append(errs, msg)
			} else {
				warns = append(warns, msg)
			}
		}
	}

	sort.Strings(errs)
	sort.Strings(warns)
	return errs, warns, nil
}

func printProfileUsage() {
	fmt.Println(`fi-fhir profile - Infer and lint Source Profiles

Usage:
  fi-fhir profile <subcommand> [options]

Subcommands:
  infer   Infer a Source Profile skeleton from sample messages
  lint    Lint a Source Profile (optionally against sample messages)

Run:
  fi-fhir profile <subcommand> --help`)
}

func printProfileInferUsage() {
	fmt.Println(`fi-fhir profile infer - Infer a Source Profile skeleton

Usage:
  fi-fhir profile infer [options] <sample-path>...

Options:
  -f, --format <format>    Input format (default: hl7v2)
      --id <id>            Profile id to set (default: inferred_profile)
      --name <name>        Profile name to set (default: Inferred Profile)
      --version <version>  Profile version to set (default: 0.1.0)
      --timezone <tz>      HL7v2 timezone (default: UTC)
      --max-files <n>      Maximum files to read from directories (default: 200)
  -o, --out <file>         Write YAML to a file instead of stdout
  -v, --verbose            Print inference summary to stderr
  -h, --help               Show this help message

Examples:
  fi-fhir profile infer --id epic_adt --name "Epic ADT Feed" testdata/adt_a01_sample.hl7
  cat testdata/adt_a01_sample.hl7 | fi-fhir profile infer --id epic_adt --name "Epic ADT Feed" -
  fi-fhir profile infer testdata/ --out profiles/inferred.yaml`)
}

func printProfileLintUsage() {
	fmt.Println(`fi-fhir profile lint - Lint a Source Profile

Usage:
  fi-fhir profile lint [options] <profile-file>

Options:
  -p, --profile <file>   Source Profile YAML file to lint
      --samples <path>   Optional sample file/dir to lint against
  -f, --format <format>  Sample format (default: hl7v2)
      --max-files <n>    Maximum files to read from directories (default: 200)
      --json             Print a machine-readable JSON report to stdout
      --strict           Treat warnings as errors (default)
      --allow-warnings   Do not fail lint on warnings
  -v, --verbose          Print sample stats (when --samples is provided)
  -h, --help             Show this help message

Examples:
  fi-fhir profile lint profiles/epic_adt.yaml
  cat testdata/adt_a01_sample.hl7 | fi-fhir profile lint profiles/epic_adt.yaml --samples -
  fi-fhir profile lint profiles/epic_adt.yaml --samples testdata/adt_a01_sample.hl7`)
}

func profileMostCommon(m map[string]int) (string, int) {
	var (
		bestVal string
		bestCnt int
	)
	for v, c := range m {
		if c > bestCnt {
			bestVal = v
			bestCnt = c
		}
	}
	return bestVal, bestCnt
}

func runParse(args []string) error {
	var (
		format       = "hl7v2"
		source       = "unknown"
		profilePath  = ""
		input        = ""
		pretty       = false
		showWarnings = false
		// CSV-specific options
		csvHeader      = true
		csvDelimiter   = ","
		csvEventType   = ""
		csvInferSchema = false
		// EDI-specific options
		ediCompanionMode = "" // "", "auto", guide ID, or guide file path
		ediCompanionDir  = "" // optional directory of YAML/JSON guide files
	)

	// Parse flags
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--format", "-f":
			if i+1 >= len(args) {
				return fmt.Errorf("--format requires a value")
			}
			i++
			format = args[i]
		case "--source", "-s":
			if i+1 >= len(args) {
				return fmt.Errorf("--source requires a value")
			}
			i++
			source = args[i]
		case "--profile":
			if i+1 >= len(args) {
				return fmt.Errorf("--profile requires a value")
			}
			i++
			profilePath = args[i]
		case "--pretty", "-p":
			pretty = true
		case "--warnings", "-w":
			showWarnings = true
		case "--header":
			csvHeader = true
		case "--no-header":
			csvHeader = false
		case "--delimiter", "-d":
			if i+1 >= len(args) {
				return fmt.Errorf("--delimiter requires a value")
			}
			i++
			csvDelimiter = args[i]
		case "--event-type", "-t":
			if i+1 >= len(args) {
				return fmt.Errorf("--event-type requires a value")
			}
			i++
			csvEventType = args[i]
		case "--infer-schema":
			csvInferSchema = true
		case "--edi-companion":
			if i+1 >= len(args) {
				return fmt.Errorf("--edi-companion requires a value")
			}
			i++
			ediCompanionMode = args[i]
		case "--edi-companion-dir":
			if i+1 >= len(args) {
				return fmt.Errorf("--edi-companion-dir requires a value")
			}
			i++
			ediCompanionDir = args[i]
		case "--help", "-h":
			printParseUsage()
			return nil
		default:
			if args[i] == "-" {
				input = args[i] // stdin
			} else if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			} else {
				input = args[i]
			}
		}
	}

	// Read input
	var data []byte
	var err error

	if input == "" || input == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(input)
	}
	if err != nil {
		return fmt.Errorf("failed to read input: %w", err)
	}

	if len(data) == 0 {
		return fmt.Errorf("empty input")
	}

	// Load Source Profile if specified
	var sourceProfile *profile.SourceProfile
	if profilePath != "" {
		registry := profile.NewRegistry()
		sourceProfile, err = registry.LoadFromFile(profilePath)
		if err != nil {
			return fmt.Errorf("failed to load profile: %w", err)
		}
	}

	// Parse based on format
	var outputData interface{}
	var warnings []events.ParseWarning

	switch format {
	case "hl7v2", "hl7":
		parser := hl7v2.NewParser(source, hl7v2.ParserConfig{})
		if sourceProfile != nil {
			parser.SetProfile(sourceProfile)
		}
		result, err := parser.ParseWithResult(string(data))
		if err != nil {
			return fmt.Errorf("parse error: %w", err)
		}
		outputData = result.Event
		warnings = result.Warnings

	case "csv", "flatfile":
		// Parse delimiter (handle special cases like \t for tab)
		delimiter := ','
		if csvDelimiter != "" {
			switch csvDelimiter {
			case "\\t", "tab", "TAB":
				delimiter = '\t'
			case "\\s", "space":
				delimiter = ' '
			case "|", "pipe":
				delimiter = '|'
			case ";", "semicolon":
				delimiter = ';'
			default:
				if len(csvDelimiter) == 1 {
					delimiter = rune(csvDelimiter[0])
				} else {
					return fmt.Errorf("invalid delimiter: %s (use single character or \\t for tab)", csvDelimiter)
				}
			}
		}

		// Map event type string to EventType
		var eventType events.EventType
		switch strings.ToLower(csvEventType) {
		case "patient", "patient_admit", "patient_update":
			eventType = events.EventPatientUpdate
		case "lab", "lab_result":
			eventType = events.EventLabResult
		case "":
			// Default - will produce generic records
		default:
			return fmt.Errorf("unknown event type: %s (supported: patient, lab)", csvEventType)
		}

		parser := csv.NewParser(source, csv.ParserConfig{
			HasHeader:   csvHeader,
			Delimiter:   delimiter,
			EventType:   eventType,
			InferSchema: csvInferSchema,
		})
		if sourceProfile != nil {
			parser.SetProfile(sourceProfile)
		}
		result, err := parser.ParseString(string(data))
		if err != nil {
			return fmt.Errorf("parse error: %w", err)
		}

		// For CSV, output all events as an array (or the full result with schema if inferring)
		if csvInferSchema {
			outputData = result
		} else {
			outputData = result.Events
		}
		warnings = result.Warnings

	case "edi", "x12", "837", "835":
		parser := edi.NewParser()
		result, err := parser.Parse(string(data))
		if err != nil {
			return fmt.Errorf("parse error: %w", err)
		}

		// Convert parse warnings to events warnings
		for _, w := range result.Warnings {
			warnings = append(warnings, events.ParseWarning{
				Phase:   w.Phase,
				Code:    w.Code,
				Message: w.Message,
			})
		}

		// Optional companion guide validation (payer-specific rules).
		effectiveCompanionMode := ediCompanionMode
		effectiveCompanionDir := ediCompanionDir
		if sourceProfile != nil && sourceProfile.EDI != nil {
			if effectiveCompanionMode == "" {
				effectiveCompanionMode = sourceProfile.EDI.CompanionGuide
			}
			if effectiveCompanionDir == "" {
				effectiveCompanionDir = sourceProfile.EDI.CompanionGuideDir
			}
		}

		if effectiveCompanionMode != "" {
			registry := companion.NewRegistry()
			if err := builtin.RegisterAll(registry); err != nil {
				return fmt.Errorf("failed to load built-in companion guides: %w", err)
			}
			if effectiveCompanionDir != "" {
				if err := registry.LoadAll(effectiveCompanionDir); err != nil {
					return fmt.Errorf("failed to load companion guides from dir: %w", err)
				}
			}

			switch strings.ToLower(effectiveCompanionMode) {
			case "auto":
				validation := companion.DetectAndValidate(result, registry)
				if validation == nil {
					info := companion.GetParseResultInfo(result)
					warnings = append(warnings, events.ParseWarning{
						Phase:    "edi_companion",
						Code:     "NO_COMPANION_GUIDE",
						Message:  fmt.Sprintf("no companion guide detected (receiver=%s tx=%s)", info.ReceiverID, info.TransactionType),
						Severity: "info",
					})
				} else {
					warnings = append(warnings, companionIssuesToWarnings(validation)...)
				}
			default:
				// Treat as a file path if it exists; otherwise treat as a guide ID.
				var guide *companion.CompanionGuide
				if st, statErr := os.Stat(effectiveCompanionMode); statErr == nil && !st.IsDir() {
					loaded, err := companion.LoadGuide(effectiveCompanionMode)
					if err != nil {
						return fmt.Errorf("failed to load companion guide: %w", err)
					}
					guide = loaded
				} else {
					guide = registry.Get(effectiveCompanionMode)
					if guide == nil {
						return fmt.Errorf("unknown companion guide %q (use --edi-companion auto or provide a guide file path)", effectiveCompanionMode)
					}
				}

				validation := companion.ValidateParseResult(result, guide)
				warnings = append(warnings, companionIssuesToWarnings(validation)...)
			}
		}

		// Map transactions to events
		var allEvents []interface{}
		for _, fg := range result.Interchange.FunctionalGroups {
			for _, tx := range fg.Transactions {
				txType := edi.GetTransactionType(tx)
				switch txType {
				case edi.Transaction837P, edi.Transaction837I, edi.Transaction837D:
					claims, err := edi.Map837ToEvents(tx, source)
					if err != nil {
						return fmt.Errorf("failed to map 837: %w", err)
					}
					for _, c := range claims {
						c.ParseWarnings = append(c.ParseWarnings, warnings...)
						allEvents = append(allEvents, c)
					}
				case edi.Transaction835:
					remittances, err := edi.Map835ToEvents(tx, source)
					if err != nil {
						return fmt.Errorf("failed to map 835: %w", err)
					}
					for _, r := range remittances {
						r.ParseWarnings = append(r.ParseWarnings, warnings...)
						allEvents = append(allEvents, r)
					}
				case edi.Transaction270:
					inquiries, err := edi.Map270ToEvents(tx, source)
					if err != nil {
						return fmt.Errorf("failed to map 270: %w", err)
					}
					for _, i := range inquiries {
						i.ParseWarnings = append(i.ParseWarnings, warnings...)
						allEvents = append(allEvents, i)
					}
				case edi.Transaction271:
					responses, err := edi.Map271ToEvents(tx, source)
					if err != nil {
						return fmt.Errorf("failed to map 271: %w", err)
					}
					for _, r := range responses {
						r.ParseWarnings = append(r.ParseWarnings, warnings...)
						allEvents = append(allEvents, r)
					}
				case edi.Transaction276:
					requests, err := edi.Map276ToEvents(tx, source)
					if err != nil {
						return fmt.Errorf("failed to map 276: %w", err)
					}
					for _, r := range requests {
						r.ParseWarnings = append(r.ParseWarnings, warnings...)
						allEvents = append(allEvents, r)
					}
				case edi.Transaction277:
					statuses, err := edi.Map277ToEvents(tx, source)
					if err != nil {
						return fmt.Errorf("failed to map 277: %w", err)
					}
					for _, s := range statuses {
						s.ParseWarnings = append(s.ParseWarnings, warnings...)
						allEvents = append(allEvents, s)
					}
				default:
					// Unknown transaction type - output raw transaction info
					allEvents = append(allEvents, map[string]interface{}{
						"type":           "unknown_transaction",
						"set_identifier": tx.SetIdentifier,
						"control_number": tx.ControlNumber,
						"segment_count":  len(tx.Segments),
					})
				}
			}
		}
		outputData = allEvents
	case "cda", "ccda":
		parser := cda.NewParser(source, &cda.ParserConfig{
			ExtractNarrative: true,
		})
		result, err := parser.ParseWithResult(data)
		if err != nil {
			return fmt.Errorf("parse error: %w", err)
		}

		// Convert parse warnings
		for _, w := range result.Warnings {
			warnings = append(warnings, events.ParseWarning{
				Phase:    "cda",
				Code:     w.Code,
				Message:  w.Message,
				Path:     w.Location,
				Severity: "warning",
			})
		}

		// Map to canonical events
		mapper := cda.NewMapperWithProfile(source, sourceProfile)
		mapResult, err := mapper.Map(result.Document)
		if err != nil {
			return fmt.Errorf("mapping error: %w", err)
		}

		// Add mapping warnings
		for _, w := range mapResult.Warnings {
			warnings = append(warnings, events.ParseWarning{
				Phase:    "mapping",
				Message:  w,
				Severity: "warning",
			})
		}

		outputData = map[string]interface{}{
			"document": result.Document,
			"patient":  mapResult.Patient,
			"events":   mapResult.Events,
		}

	case "fhir":
		return fmt.Errorf("FHIR parser not yet implemented")
	default:
		return fmt.Errorf("unknown format: %s (supported: hl7v2, csv, edi, cda, fhir)", format)
	}

	// Optionally validate terminology version pins (adds ParseWarnings or fails, depending on policy).
	dbURL, pins, policy := loadTerminologyPinConfigFromEnv()
	pinWarnings, err := checkTerminologyPins(context.Background(), dbURL, pins, policy)
	if err != nil {
		return err
	}
	if len(pinWarnings) > 0 {
		warnings = append(warnings, pinWarnings...)
		appendParseWarningsToOutputData(outputData, pinWarnings)
	}

	// Print warnings to stderr if requested
	if showWarnings && len(warnings) > 0 {
		fmt.Fprintf(os.Stderr, "Warnings (%d):\n", len(warnings))
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "  [%s] %s: %s", w.Phase, w.Code, w.Message)
			if w.Path != "" {
				fmt.Fprintf(os.Stderr, " (at %s)", w.Path)
			}
			fmt.Fprintln(os.Stderr)
		}
	}

	// Output JSON
	var output []byte
	if pretty {
		output, err = json.MarshalIndent(outputData, "", "  ")
	} else {
		output, err = json.Marshal(outputData)
	}
	if err != nil {
		return fmt.Errorf("failed to marshal event: %w", err)
	}

	fmt.Println(string(output))
	return nil
}

func printParseUsage() {
	fmt.Println(`fi-fhir parse - Parse healthcare messages

Usage:
  fi-fhir parse [options] <file>

Options:
  -f, --format <format>   Input format: hl7v2, csv, edi, cda, fhir (default: hl7v2)
  -s, --source <name>     Source system identifier (default: unknown)
      --profile <file>    Source Profile YAML file for custom parsing rules
  -p, --pretty            Pretty-print JSON output
  -w, --warnings          Show parse warnings on stderr
  -h, --help              Show this help message

CSV Options:
      --header            First row contains column headers (default: true)
      --no-header         First row is data, not headers
  -d, --delimiter <char>  Field delimiter (default: comma)
                          Special values: \t or tab, |, ;, space
  -t, --event-type <type> Event type to produce: patient, lab (default: generic)
      --infer-schema      Analyze columns and output inferred schema with events

EDI Options:
      --edi-companion <mode>     Companion guide validation: auto | <guide-id> | <path-to-guide.yaml>
      --edi-companion-dir <dir>  Load additional guide files from a directory (YAML/JSON)

Arguments:
  <file>                  Input file path, or "-" for stdin

Examples:
  # Parse HL7v2 message
  fi-fhir parse message.hl7
  fi-fhir parse --format hl7v2 --source "lab_system" --pretty message.hl7
  fi-fhir parse --profile profiles/epic_adt.yaml message.hl7

  # Parse CSV patient data
  fi-fhir parse -f csv -t patient --pretty patients.csv

  # Parse tab-separated lab results
  fi-fhir parse -f csv -d tab -t lab lab_results.tsv

  # Analyze CSV schema without specifying event type
  fi-fhir parse -f csv --infer-schema --pretty data.csv

  # Parse EDI X12 837 claim
  fi-fhir parse -f edi --source "clearinghouse" claim.edi

  # Parse EDI X12 837 claim with companion guide validation (auto-detect)
  fi-fhir parse -f edi --edi-companion auto --warnings claim.edi

  # Parse EDI X12 835 remittance
  fi-fhir parse -f 835 --pretty remittance.edi

  # Parse from stdin
  cat message.hl7 | fi-fhir parse -f hl7v2 -`)
}

func companionIssuesToWarnings(result *companion.ValidationResult) []events.ParseWarning {
	if result == nil {
		return nil
	}

	var out []events.ParseWarning

	// Include the guide used for easier debugging.
	if result.GuideID != "" {
		out = append(out, events.ParseWarning{
			Phase:    "edi_companion",
			Code:     "COMPANION_GUIDE",
			Message:  fmt.Sprintf("validated against companion guide %q", result.GuideID),
			Severity: "info",
		})
	}

	appendIssue := func(issue companion.ValidationIssue) {
		msg := issue.Message
		if issue.Value != "" {
			msg = fmt.Sprintf("%s (value=%q)", msg, issue.Value)
		}
		out = append(out, events.ParseWarning{
			Phase:    "edi_companion",
			Code:     issue.Code,
			Message:  msg,
			Path:     issue.Path,
			Severity: string(issue.Severity),
		})
	}

	for _, issue := range result.Info {
		appendIssue(issue)
	}
	for _, issue := range result.Warnings {
		appendIssue(issue)
	}
	for _, issue := range result.Errors {
		appendIssue(issue)
	}

	return out
}

func printCompanionUsage() {
	fmt.Print(`fi-fhir companion - EDI companion guide utilities

Usage:
  fi-fhir companion list [--dir <dir>] [--json]
  fi-fhir companion show <guide-id> [--dir <dir>] [--format yaml|json]
  fi-fhir companion validate <guide.(yaml|yml|json)>
  fi-fhir companion export <guide-id> <out.(yaml|yml|json)> [--dir <dir>]

Flags:
  --dir <dir>        Load additional guide files from a directory (YAML/JSON)
  --format <format>  Output format for show/export: yaml | json (default: yaml)
  --json             JSON output for list
`)
}

func runCompanion(args []string) error {
	if len(args) == 0 {
		printCompanionUsage()
		return nil
	}

	subcmd := args[0]
	if subcmd == "--help" || subcmd == "-h" || subcmd == "help" {
		printCompanionUsage()
		return nil
	}

	loadRegistry := func(dir string) (*companion.Registry, error) {
		registry := companion.NewRegistry()
		if err := builtin.RegisterAll(registry); err != nil {
			return nil, fmt.Errorf("failed to load built-in companion guides: %w", err)
		}
		if dir != "" {
			if err := registry.LoadAll(dir); err != nil {
				return nil, fmt.Errorf("failed to load companion guides from dir: %w", err)
			}
		}
		return registry, nil
	}

	parseFlags := func(in []string) (positional []string, dir string, format string, jsonOut bool, help bool, err error) {
		format = "yaml"
		for i := 0; i < len(in); i++ {
			switch in[i] {
			case "--dir":
				if i+1 >= len(in) {
					return nil, "", "", false, false, fmt.Errorf("--dir requires a value")
				}
				i++
				dir = in[i]
			case "--format":
				if i+1 >= len(in) {
					return nil, "", "", false, false, fmt.Errorf("--format requires a value")
				}
				i++
				format = strings.ToLower(in[i])
			case "--json":
				jsonOut = true
			case "--help", "-h":
				return nil, "", "", false, true, nil
			default:
				if strings.HasPrefix(in[i], "-") {
					return nil, "", "", false, false, fmt.Errorf("unknown flag: %s", in[i])
				}
				positional = append(positional, in[i])
			}
		}
		if format != "yaml" && format != "json" {
			return nil, "", "", false, false, fmt.Errorf("invalid --format %q (expected yaml or json)", format)
		}
		return positional, dir, format, jsonOut, false, nil
	}

	switch subcmd {
	case "list":
		positional, dir, _, jsonOut, help, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		if help {
			printCompanionUsage()
			return nil
		}
		if len(positional) != 0 {
			return fmt.Errorf("unexpected args: %v", positional)
		}

		registry, err := loadRegistry(dir)
		if err != nil {
			return err
		}

		guides := registry.All()
		sort.Slice(guides, func(i, j int) bool { return guides[i].ID < guides[j].ID })

		if jsonOut {
			type item struct {
				ID               string   `json:"id"`
				Name             string   `json:"name"`
				PayerID          string   `json:"payer_id,omitempty"`
				ReceiverIDs      []string `json:"receiver_ids,omitempty"`
				BaseGuide        string   `json:"base_guide,omitempty"`
				TransactionTypes []string `json:"transaction_types,omitempty"`
			}
			out := make([]item, 0, len(guides))
			for _, g := range guides {
				out = append(out, item{
					ID:               g.ID,
					Name:             g.Name,
					PayerID:          g.PayerID,
					ReceiverIDs:      g.ReceiverIDs,
					BaseGuide:        g.BaseGuide,
					TransactionTypes: g.TransactionTypes,
				})
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(out)
		}

		for _, g := range guides {
			line := g.ID
			if g.Name != "" {
				line += " - " + g.Name
			}
			fmt.Println(line)
		}
		return nil

	case "show":
		positional, dir, format, _, help, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		if help {
			printCompanionUsage()
			return nil
		}
		if len(positional) != 1 {
			return fmt.Errorf("usage: fi-fhir companion show <guide-id> [--dir <dir>] [--format yaml|json]")
		}

		registry, err := loadRegistry(dir)
		if err != nil {
			return err
		}

		guide := registry.Get(positional[0])
		if guide == nil {
			return fmt.Errorf("unknown companion guide %q (use `fi-fhir companion list`)", positional[0])
		}

		switch format {
		case "yaml":
			return companion.SaveGuideToYAML(guide, os.Stdout)
		case "json":
			return companion.SaveGuideToJSON(guide, os.Stdout, true)
		default:
			return fmt.Errorf("invalid --format %q", format)
		}

	case "validate":
		positional, _, _, _, help, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		if help {
			printCompanionUsage()
			return nil
		}
		if len(positional) != 1 {
			return fmt.Errorf("usage: fi-fhir companion validate <guide.(yaml|yml|json)>")
		}
		guide, err := companion.LoadGuide(positional[0])
		if err != nil {
			return err
		}
		fmt.Printf("ok: %s (%s)\n", guide.ID, guide.Name)
		return nil

	case "export":
		positional, dir, format, _, help, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		if help {
			printCompanionUsage()
			return nil
		}
		if len(positional) != 2 {
			return fmt.Errorf("usage: fi-fhir companion export <guide-id> <out.(yaml|yml|json)> [--dir <dir>]")
		}

		registry, err := loadRegistry(dir)
		if err != nil {
			return err
		}

		guide := registry.Get(positional[0])
		if guide == nil {
			return fmt.Errorf("unknown companion guide %q (use `fi-fhir companion list`)", positional[0])
		}

		var buf bytes.Buffer
		switch format {
		case "yaml":
			if err := companion.SaveGuideToYAML(guide, &buf); err != nil {
				return err
			}
		case "json":
			if err := companion.SaveGuideToJSON(guide, &buf, true); err != nil {
				return err
			}
		}

		if err := os.WriteFile(positional[1], buf.Bytes(), 0600); err != nil {
			return fmt.Errorf("failed to write %s: %w", positional[1], err)
		}
		return nil

	default:
		return fmt.Errorf("unknown companion subcommand: %s (use `fi-fhir companion --help`)", subcmd)
	}
}

func runValidate(args []string) error {
	var (
		profilePath = ""
		messagePath = ""
		format      = "hl7v2"
		verbose     = false
	)

	// Parse flags
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--profile", "-p":
			if i+1 >= len(args) {
				return fmt.Errorf("--profile requires a value")
			}
			i++
			profilePath = args[i]
		case "--message", "-m":
			if i+1 >= len(args) {
				return fmt.Errorf("--message requires a value")
			}
			i++
			messagePath = args[i]
		case "--format", "-f":
			if i+1 >= len(args) {
				return fmt.Errorf("--format requires a value")
			}
			i++
			format = args[i]
		case "--verbose", "-v":
			verbose = true
		case "--help", "-h":
			printValidateUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			// Positional argument - treat as profile if no profile specified
			if profilePath == "" {
				profilePath = args[i]
			}
		}
	}

	if profilePath == "" {
		return fmt.Errorf("no profile specified. Use --profile <file>")
	}

	// Validate the profile
	validationErrors := validateProfile(profilePath, verbose)
	if len(validationErrors) > 0 {
		fmt.Fprintf(os.Stderr, "Profile validation failed with %d error(s):\n", len(validationErrors))
		for _, err := range validationErrors {
			fmt.Fprintf(os.Stderr, "  - %s\n", err)
		}
		return fmt.Errorf("profile validation failed")
	}

	fmt.Printf("Profile %s is valid.\n", profilePath)

	// If a message is specified, validate it against the profile
	if messagePath != "" {
		messageErrors := validateMessage(profilePath, messagePath, format, verbose)
		if len(messageErrors) > 0 {
			fmt.Fprintf(os.Stderr, "Message validation failed with %d error(s):\n", len(messageErrors))
			for _, err := range messageErrors {
				fmt.Fprintf(os.Stderr, "  - %s\n", err)
			}
			return fmt.Errorf("message validation failed")
		}
		fmt.Printf("Message %s is valid against profile.\n", messagePath)
	}

	return nil
}

func validateProfile(profilePath string, verbose bool) []string {
	var errors []string

	// Check file exists
	if _, err := os.Stat(profilePath); os.IsNotExist(err) {
		return []string{fmt.Sprintf("file not found: %s", profilePath)}
	}

	// Load the profile
	registry := profile.NewRegistry()
	loadedProfile, err := registry.LoadFromFile(profilePath)
	if err != nil {
		return []string{fmt.Sprintf("failed to parse profile: %v", err)}
	}

	// Validate required fields
	if loadedProfile.ID == "" {
		errors = append(errors, "source_profile.id is required")
	}
	if loadedProfile.Name == "" {
		errors = append(errors, "source_profile.name is required")
	}

	// Validate HL7v2 config if present
	if loadedProfile.HL7v2 != nil {
		// Check version format
		if loadedProfile.HL7v2.DefaultVersion != "" {
			validVersions := []string{"2.3", "2.3.1", "2.4", "2.5", "2.5.1", "2.6", "2.7", "2.7.1", "2.8"}
			versionValid := false
			for _, v := range validVersions {
				if loadedProfile.HL7v2.DefaultVersion == v {
					versionValid = true
					break
				}
			}
			if !versionValid {
				errors = append(errors, fmt.Sprintf("invalid HL7v2 version: %s (expected one of: %v)",
					loadedProfile.HL7v2.DefaultVersion, validVersions))
			}
		}

		if verbose {
			fmt.Printf("  HL7v2 config:\n")
			fmt.Printf("    Version: %s\n", loadedProfile.HL7v2.DefaultVersion)
			fmt.Printf("    Timezone: %s\n", loadedProfile.HL7v2.Timezone)
		}
	}

	// Validate Z-segment mappings if present
	if loadedProfile.ZSegments != nil {
		for segID, mappings := range loadedProfile.ZSegments.Mappings {
			if len(segID) < 2 || segID[0] != 'Z' {
				errors = append(errors, fmt.Sprintf("invalid Z-segment ID: %s (must start with 'Z')", segID))
			}
			for i, mapping := range mappings {
				if mapping.Field < 1 {
					errors = append(errors, fmt.Sprintf("%s mapping %d: field must be >= 1", segID, i))
				}
				if mapping.Target == "" {
					errors = append(errors, fmt.Sprintf("%s mapping %d: target is required", segID, i))
				}
				validTypes := []string{"string", "integer", "float", "boolean", "date", "datetime"}
				typeValid := false
				for _, t := range validTypes {
					if mapping.Type == t {
						typeValid = true
						break
					}
				}
				if !typeValid && mapping.Type != "" {
					errors = append(errors, fmt.Sprintf("%s mapping %d: invalid type %q (expected one of: %v)",
						segID, i, mapping.Type, validTypes))
				}
			}
		}

		if verbose && len(loadedProfile.ZSegments.Mappings) > 0 {
			fmt.Printf("  Z-segment mappings:\n")
			for segID, mappings := range loadedProfile.ZSegments.Mappings {
				fmt.Printf("    %s: %d field(s)\n", segID, len(mappings))
			}
		}
	}

	// Validate terminology mappings if present
	if loadedProfile.Terminology != nil {
		for i, mapping := range loadedProfile.Terminology.Mappings {
			if mapping.SourceSystem == "" {
				errors = append(errors, fmt.Sprintf("terminology mapping %d: source_system is required", i))
			}
			if mapping.TargetSystem == "" {
				errors = append(errors, fmt.Sprintf("terminology mapping %d: target_system is required", i))
			}
			if mapping.File == "" {
				errors = append(errors, fmt.Sprintf("terminology mapping %d: file is required", i))
			}
		}

		if verbose && len(loadedProfile.Terminology.Mappings) > 0 {
			fmt.Printf("  Terminology mappings:\n")
			for _, m := range loadedProfile.Terminology.Mappings {
				fmt.Printf("    %s -> %s (file: %s)\n", m.SourceSystem, m.TargetSystem, m.File)
			}
		}
	}

	if verbose {
		fmt.Printf("Profile ID: %s\n", loadedProfile.ID)
		fmt.Printf("Profile Name: %s\n", loadedProfile.Name)
		if loadedProfile.Version != "" {
			fmt.Printf("Profile Version: %s\n", loadedProfile.Version)
		}
	}

	return errors
}

func validateMessage(profilePath, messagePath, format string, verbose bool) []string {
	var errors []string

	// Load profile
	registry := profile.NewRegistry()
	loadedProfile, err := registry.LoadFromFile(profilePath)
	if err != nil {
		return []string{fmt.Sprintf("failed to load profile: %v", err)}
	}

	// Read message
	data, err := os.ReadFile(messagePath)
	if err != nil {
		return []string{fmt.Sprintf("failed to read message: %v", err)}
	}

	// Parse message
	switch format {
	case "hl7v2", "hl7":
		parser := hl7v2.NewParser("validation", hl7v2.ParserConfig{})
		parser.SetProfile(loadedProfile)
		result, err := parser.ParseWithResult(string(data))
		if err != nil {
			errors = append(errors, fmt.Sprintf("parse error: %v", err))
			return errors
		}

		// Report warnings as validation issues.
		// HL7v2 parsing is intentionally tolerant; this command is for surfacing
		// anomalies that should be reviewed, even if parsing can proceed.
		for _, w := range result.Warnings {
			errors = append(errors, fmt.Sprintf("[%s] %s: %s (at %s)", w.Phase, w.Code, w.Message, w.Path))
			if verbose {
				fmt.Printf("  Warning: [%s] %s: %s (at %s)\n", w.Phase, w.Code, w.Message, w.Path)
			}
		}

		if verbose {
			fmt.Printf("  Message type: %s\n", result.ProfileID)
			fmt.Printf("  Warnings: %d\n", len(result.Warnings))
		}
	default:
		errors = append(errors, fmt.Sprintf("unsupported format: %s", format))
	}

	return errors
}

func printValidateUsage() {
	fmt.Println(`fi-fhir validate - Validate Source Profiles and messages

Usage:
  fi-fhir validate [options] <profile-file>

Options:
  -p, --profile <file>    Source Profile YAML file to validate
  -m, --message <file>    Optional message file to validate against the profile
  -f, --format <format>   Message format: hl7v2 (default: hl7v2)
  -v, --verbose           Show detailed validation information
  -h, --help              Show this help message

Arguments:
  <profile-file>          Source Profile YAML file (if --profile not used)

Validation Checks:
  Profile:
    - YAML syntax validity
    - Required fields (id, name)
    - HL7v2 version format
    - Z-segment mapping validity
    - Terminology mapping completeness

  Message (if --message provided):
    - Parses successfully with the profile
    - Reports any parse warnings as issues

Examples:
  # Validate a profile
  fi-fhir validate profiles/lab_interface.yaml

  # Validate with verbose output
  fi-fhir validate --verbose profiles/epic_adt.yaml

  # Validate a message against a profile
  fi-fhir validate --profile profiles/lab_interface.yaml --message message.hl7`)
}

func runWorkflow(args []string) error {
	if len(args) == 0 {
		printWorkflowUsage()
		return nil
	}

	switch args[0] {
	case "run":
		return runWorkflowRun(args[1:])
	case "consume":
		return runWorkflowConsume(args[1:])
	case "validate":
		return runWorkflowValidate(args[1:])
	case "dry-run":
		return runWorkflowDryRun(args[1:])
	case "record":
		return runWorkflowRecord(args[1:])
	case "replay":
		return runWorkflowReplay(args[1:])
	case "simulate":
		return runWorkflowSimulate(args[1:])
	case "generate":
		return runWorkflowGenerate(args[1:])
	case "explain":
		return runWorkflowExplain(args[1:])
	case "cel":
		return runWorkflowCEL(args[1:])
	case "help", "--help", "-h":
		printWorkflowUsage()
		return nil
	default:
		return fmt.Errorf("unknown workflow subcommand: %s", args[0])
	}
}

func runWorkflowRun(args []string) error {
	var (
		configPath = ""
		input      = ""
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--help", "-h":
			printWorkflowUsage()
			return nil
		default:
			if args[i] == "-" {
				input = args[i]
			} else if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			} else {
				input = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}

	// Load workflow
	w, err := workflow.LoadWorkflow(configPath)
	if err != nil {
		return fmt.Errorf("failed to load workflow: %w", err)
	}

	if err := validateWorkflowConfiguration(w); err != nil {
		return err
	}

	// Read input events (JSON array or newline-delimited JSON)
	var data []byte
	if input == "" || input == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(input)
	}
	if err != nil {
		return fmt.Errorf("failed to read input: %w", err)
	}

	// Parse events
	evts, err := parseEventInput(data)
	if err != nil {
		return fmt.Errorf("failed to parse events: %w", err)
	}

	// Create engine and process
	engine, err := workflow.NewEngine(w)
	if err != nil {
		return fmt.Errorf("failed to create workflow engine: %w", err)
	}

	var totalMatched, totalErrors int
	for i, evt := range evts {
		result := engine.Process(evt)
		for _, rr := range result.RouteResults {
			if rr.Matched {
				totalMatched++
			}
			totalErrors += len(rr.ActionErrors)
			for _, e := range rr.ActionErrors {
				fmt.Fprintf(os.Stderr, "Event %d, route %s: %v\n", i, rr.RouteName, e)
			}
		}
	}

	fmt.Printf("Processed %d events, %d route matches, %d errors\n",
		len(evts), totalMatched, totalErrors)

	if totalErrors > 0 {
		return fmt.Errorf("workflow completed with %d errors", totalErrors)
	}
	return nil
}

func runWorkflowValidate(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("workflow file path required")
	}

	configPath := args[0]
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--help", "-h":
			printWorkflowUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] != '-' {
				configPath = args[i]
			}
		}
	}

	w, err := workflow.LoadWorkflow(configPath)
	if err != nil {
		return fmt.Errorf("failed to load workflow: %w", err)
	}

	if err := validateWorkflowConfiguration(w); err != nil {
		return err
	}

	fmt.Printf("Workflow '%s' is valid.\n", w.Name)
	fmt.Printf("  Version: %s\n", w.Version)
	fmt.Printf("  Routes: %d\n", len(w.Routes))
	for _, r := range w.Routes {
		fmt.Printf("    - %s (%d actions)\n", r.Name, len(r.Actions))
	}

	return nil
}

func runWorkflowDryRun(args []string) error {
	var (
		configPath = ""
		input      = ""
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--help", "-h":
			printWorkflowUsage()
			return nil
		default:
			if args[i] == "-" {
				input = args[i]
			} else if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			} else {
				input = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}

	w, err := workflow.LoadWorkflow(configPath)
	if err != nil {
		return fmt.Errorf("failed to load workflow: %w", err)
	}

	if err := validateWorkflowConfiguration(w); err != nil {
		return err
	}

	var data []byte
	if input == "" || input == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(input)
	}
	if err != nil {
		return fmt.Errorf("failed to read input: %w", err)
	}

	evts, err := parseEventInput(data)
	if err != nil {
		return fmt.Errorf("failed to parse events: %w", err)
	}

	engine, err := workflow.NewEngine(w)
	if err != nil {
		return fmt.Errorf("failed to create workflow engine: %w", err)
	}

	fmt.Println("Dry-run results:")
	for i, evt := range evts {
		result := engine.DryRun(evt)
		fmt.Printf("\nEvent %d:\n", i)
		for _, rr := range result.RouteResults {
			status := "NO MATCH"
			if rr.Matched {
				status = fmt.Sprintf("MATCH - would run %d action(s)", rr.ActionsRun)
			}
			fmt.Printf("  Route '%s': %s\n", rr.RouteName, status)
		}
	}

	return nil
}

func runWorkflowRecord(args []string) error {
	var (
		configPath = ""
		outputPath = ""
		input      = ""
	)

	for i := 0; i < len(args); {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			configPath = args[i+1]
			i += 2
			continue
		case "--output", "-o":
			if i+1 >= len(args) {
				return fmt.Errorf("--output requires a value")
			}
			outputPath = args[i+1]
			i += 2
			continue
		case "--help", "-h":
			printWorkflowRecordUsage()
			return nil
		default:
			if args[i] == "-" {
				input = args[i]
			} else if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			} else {
				input = args[i]
			}
		}
		i++
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}
	if outputPath == "" {
		return fmt.Errorf("--output is required")
	}

	// Load workflow
	w, err := workflow.LoadWorkflow(configPath)
	if err != nil {
		return fmt.Errorf("failed to load workflow: %w", err)
	}

	// Read input events
	var data []byte
	if input == "" || input == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(input)
	}
	if err != nil {
		return fmt.Errorf("failed to read input: %w", err)
	}

	evts, err := parseEventInput(data)
	if err != nil {
		return fmt.Errorf("failed to parse events: %w", err)
	}

	// Create recording engine
	recorder := workflow.NewMemoryRecorder()
	engine, err := workflow.NewRecordingEngine(w, recorder)
	if err != nil {
		return fmt.Errorf("failed to create recording engine: %w", err)
	}

	// Process events
	var totalMatched, totalErrors int
	for i, evt := range evts {
		result := engine.Process(evt)
		for _, rr := range result.RouteResults {
			if rr.Matched {
				totalMatched++
			}
			totalErrors += len(rr.ActionErrors)
			for _, e := range rr.ActionErrors {
				fmt.Fprintf(os.Stderr, "Event %d, route %s: %v\n", i, rr.RouteName, e)
			}
		}
	}

	// Export recordings
	if err := recorder.Export(outputPath); err != nil {
		return fmt.Errorf("failed to export recordings: %w", err)
	}

	fmt.Printf("Processed %d events, %d route matches, %d errors\n",
		len(evts), totalMatched, totalErrors)
	fmt.Printf("Recorded %d events to %s\n", recorder.Len(), outputPath)

	return nil
}

func runWorkflowReplay(args []string) error {
	var (
		configPath     = ""
		recordingsPath = ""
		eventTypes     []string
		sources        []string
		limit          = 0
		showDiffs      = false
		outputPath     = ""
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--recordings", "-r":
			if i+1 >= len(args) {
				return fmt.Errorf("--recordings requires a value")
			}
			i++
			recordingsPath = args[i]
		case "--event-type", "-t":
			if i+1 >= len(args) {
				return fmt.Errorf("--event-type requires a value")
			}
			i++
			eventTypes = append(eventTypes, args[i])
		case "--source", "-s":
			if i+1 >= len(args) {
				return fmt.Errorf("--source requires a value")
			}
			i++
			sources = append(sources, args[i])
		case "--limit", "-l":
			if i+1 >= len(args) {
				return fmt.Errorf("--limit requires a value")
			}
			i++
			if _, err := fmt.Sscanf(args[i], "%d", &limit); err != nil {
				return fmt.Errorf("invalid limit: %s", args[i])
			}
		case "--diffs", "-d":
			showDiffs = true
		case "--output", "-o":
			if i+1 >= len(args) {
				return fmt.Errorf("--output requires a value")
			}
			i++
			outputPath = args[i]
		case "--help", "-h":
			printWorkflowReplayUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			if recordingsPath == "" {
				recordingsPath = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}
	if recordingsPath == "" {
		return fmt.Errorf("recordings file path is required")
	}

	// Load workflow
	w, err := workflow.LoadWorkflow(configPath)
	if err != nil {
		return fmt.Errorf("failed to load workflow: %w", err)
	}

	// Create engine
	engine, err := workflow.NewEngine(w)
	if err != nil {
		return fmt.Errorf("failed to create engine: %w", err)
	}

	// Load recordings
	recorder := workflow.NewMemoryRecorder()
	if err := recorder.Import(recordingsPath); err != nil {
		return fmt.Errorf("failed to load recordings: %w", err)
	}

	// Create replayer
	replayer := workflow.NewEventReplayer(engine, recorder)

	// Run replay
	config := &workflow.ReplayConfig{
		EventTypes: eventTypes,
		Sources:    sources,
		Limit:      limit,
	}

	summary, err := replayer.Replay(context.Background(), config)
	if err != nil {
		return fmt.Errorf("replay failed: %w", err)
	}

	// Output summary
	fmt.Printf("Replay Summary:\n")
	fmt.Printf("  Total events: %d\n", summary.TotalEvents)
	fmt.Printf("  Routing matches: %d\n", summary.MatchedRouting)
	fmt.Printf("  Routing differences: %d\n", summary.DifferentRouting)
	fmt.Printf("  Error state matches: %d\n", summary.MatchedErrors)
	fmt.Printf("  Error state differences: %d\n", summary.DifferentErrors)
	fmt.Printf("  Duration: %v\n", summary.TotalDuration)

	// Show diffs if requested
	if showDiffs && len(summary.Diffs) > 0 {
		fmt.Printf("\nDifferences:\n")
		for _, diff := range summary.Diffs {
			fmt.Printf("  Event %s:\n", diff.EventID)
			if !diff.RoutingMatch {
				if len(diff.AddedRoutes) > 0 {
					fmt.Printf("    Added routes: %v\n", diff.AddedRoutes)
				}
				if len(diff.RemovedRoutes) > 0 {
					fmt.Printf("    Removed routes: %v\n", diff.RemovedRoutes)
				}
			}
			if !diff.ErrorMatch {
				if len(diff.OriginalErrors) > 0 {
					fmt.Printf("    Original errors: %v\n", diff.OriginalErrors)
				}
				if len(diff.ReplayErrors) > 0 {
					fmt.Printf("    Replay errors: %v\n", diff.ReplayErrors)
				}
			}
		}
	}

	// Write output file if specified
	if outputPath != "" {
		outputData, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal summary: %w", err)
		}
		if err := os.WriteFile(outputPath, outputData, 0644); err != nil {
			return fmt.Errorf("failed to write output: %w", err)
		}
		fmt.Printf("\nSummary written to %s\n", outputPath)
	}

	// Exit with error if there are differences
	if summary.DifferentRouting > 0 || summary.DifferentErrors > 0 {
		return fmt.Errorf("replay detected %d routing and %d error differences",
			summary.DifferentRouting, summary.DifferentErrors)
	}

	return nil
}

func runWorkflowSimulate(args []string) error {
	var (
		configPath = ""
		input      = ""
		outputPath = ""
		verbose    = false
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--output", "-o":
			if i+1 >= len(args) {
				return fmt.Errorf("--output requires a value")
			}
			i++
			outputPath = args[i]
		case "--verbose", "-v":
			verbose = true
		case "--help", "-h":
			printWorkflowSimulateUsage()
			return nil
		default:
			if args[i] == "-" {
				input = args[i]
			} else if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			} else {
				input = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}

	// Load workflow
	w, err := workflow.LoadWorkflow(configPath)
	if err != nil {
		return fmt.Errorf("failed to load workflow: %w", err)
	}

	// Read input events
	var data []byte
	if input == "" || input == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(input)
	}
	if err != nil {
		return fmt.Errorf("failed to read input: %w", err)
	}

	evts, err := parseEventInput(data)
	if err != nil {
		return fmt.Errorf("failed to parse events: %w", err)
	}

	// Create simulation engine
	sim, err := workflow.NewSimulationEngine(w)
	if err != nil {
		return fmt.Errorf("failed to create simulation engine: %w", err)
	}

	// Process events
	for _, evt := range evts {
		sim.Process(evt)
	}

	// Generate report
	report := sim.Report()

	// Output summary
	fmt.Printf("Simulation Report:\n")
	fmt.Printf("  Events processed: %d\n", len(evts))
	fmt.Printf("  Total actions: %d\n", report.TotalActions)
	fmt.Printf("  Actions by type:\n")
	for actionType, count := range report.ActionsByType {
		fmt.Printf("    %s: %d\n", actionType, count)
	}

	if len(report.Errors) > 0 {
		fmt.Printf("  Errors: %d\n", len(report.Errors))
		for _, e := range report.Errors {
			fmt.Fprintf(os.Stderr, "    - %s\n", e)
		}
	}

	// Show detailed invocations if verbose
	if verbose {
		fmt.Printf("\nAction Invocations:\n")
		for i, inv := range report.Invocations {
			fmt.Printf("  %d. %s\n", i+1, inv.ActionType)
			if inv.Error != "" {
				fmt.Printf("     Error: %s\n", inv.Error)
			}
		}
	}

	// Write output file if specified
	if outputPath != "" {
		outputData, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal report: %w", err)
		}
		if err := os.WriteFile(outputPath, outputData, 0644); err != nil {
			return fmt.Errorf("failed to write output: %w", err)
		}
		fmt.Printf("\nReport written to %s\n", outputPath)
	}

	return nil
}

func printWorkflowRecordUsage() {
	fmt.Println(`fi-fhir workflow record - Process events and record for replay

Usage:
  fi-fhir workflow record --config <workflow.yaml> --output <recordings.json> [events.json]

Options:
  -c, --config <file>   Workflow YAML configuration file (required)
  -o, --output <file>   Output file for recorded events (required)
  -h, --help            Show this help message

Arguments:
  [events.json]         Input events file, or "-" for stdin

Description:
  Processes events through the workflow and records each event along with
  its processing result. The recordings can later be replayed to test
  workflow changes.

Examples:
  # Record events from a file
  fi-fhir workflow record -c workflow.yaml -o recordings.json events.json

  # Record from piped input
  fi-fhir parse -f hl7v2 message.hl7 | fi-fhir workflow record -c workflow.yaml -o recordings.json -`)
}

func printWorkflowReplayUsage() {
	fmt.Println(`fi-fhir workflow replay - Replay recorded events and compare results

Usage:
  fi-fhir workflow replay --config <workflow.yaml> <recordings.json>

Options:
  -c, --config <file>     Workflow YAML configuration file (required)
  -r, --recordings <file> Recordings file from 'workflow record' (or positional arg)
  -t, --event-type <type> Filter by event type (can be repeated)
  -s, --source <source>   Filter by source (can be repeated)
  -l, --limit <n>         Maximum number of events to replay
  -d, --diffs             Show detailed differences
  -o, --output <file>     Write summary JSON to file
  -h, --help              Show this help message

Description:
  Replays recorded events through a workflow and compares the results with
  the original processing. This is useful for:
  - Testing workflow changes don't break existing behavior
  - Debugging production issues by replaying problematic events
  - Regression testing after workflow modifications

Exit Codes:
  0  All events replayed with same results
  1  Differences detected between original and replay

Examples:
  # Replay all events and show differences
  fi-fhir workflow replay -c workflow.yaml -d recordings.json

  # Replay only patient_admit events
  fi-fhir workflow replay -c workflow.yaml -t patient_admit recordings.json

  # Replay with JSON output for CI
  fi-fhir workflow replay -c workflow.yaml -o results.json recordings.json`)
}

func printWorkflowSimulateUsage() {
	fmt.Println(`fi-fhir workflow simulate - Process events with mock actions

Usage:
  fi-fhir workflow simulate --config <workflow.yaml> [events.json]

Options:
  -c, --config <file>   Workflow YAML configuration file (required)
  -o, --output <file>   Write simulation report JSON to file
  -v, --verbose         Show detailed action invocations
  -h, --help            Show this help message

Arguments:
  [events.json]         Input events file, or "-" for stdin

Description:
  Processes events through the workflow with all actions replaced by mocks.
  No real HTTP calls, database writes, or queue publishes occur. This is
  useful for:
  - Testing event routing without side effects
  - Verifying which actions would be triggered
  - Understanding workflow behavior in isolation

Examples:
  # Simulate processing and show report
  fi-fhir workflow simulate -c workflow.yaml events.json

  # Verbose output with all invocations
  fi-fhir workflow simulate -c workflow.yaml -v events.json

  # Save report to file
  fi-fhir workflow simulate -c workflow.yaml -o report.json events.json`)
}

// parseEventInput parses JSON input as either an array or newline-delimited objects.
func parseEventInput(data []byte) ([]interface{}, error) {
	data = []byte(strings.TrimSpace(string(data)))
	if len(data) == 0 {
		return nil, fmt.Errorf("empty input")
	}

	// Try parsing as array first
	if data[0] == '[' {
		var arr []map[string]interface{}
		if err := json.Unmarshal(data, &arr); err != nil {
			return nil, fmt.Errorf("failed to parse JSON array: %w", err)
		}
		result := make([]interface{}, len(arr))
		for i, m := range arr {
			result[i] = m
		}
		return result, nil
	}

	// Try newline-delimited JSON
	lines := strings.Split(string(data), "\n")
	var result []interface{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			return nil, fmt.Errorf("failed to parse JSON line: %w", err)
		}
		result = append(result, m)
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("no events found in input")
	}

	return result, nil
}

func printWorkflowUsage() {
	fmt.Println(`fi-fhir workflow - Event routing and action execution

Usage:
  fi-fhir workflow <subcommand> [options]

Subcommands:
  run       Process events through workflow routes
  consume   Consume Kafka, Redis Streams, or Pub/Sub events through a workflow
  validate  Validate workflow configuration
  dry-run   Simulate workflow without executing actions
  record    Process events and record for replay
  replay    Replay recorded events and compare results
  simulate  Process events with mock actions (no side effects)
  generate  Generate workflow YAML from natural language description (LLM)
  explain   Explain workflow configuration in plain English (LLM)
  cel       Generate CEL expressions from natural language (LLM)

Options:
  -c, --config <file>   Workflow YAML configuration file
  -h, --help            Show this help message

Examples:
  # Run workflow on events file
  fi-fhir workflow run --config workflow.yaml events.json

  # Run workflow from piped parse output
  fi-fhir parse -f csv -t patient patients.csv | fi-fhir workflow run -c workflow.yaml -

  # Validate workflow configuration
  fi-fhir workflow validate workflow.yaml

  # Dry-run to see what would match
  fi-fhir workflow dry-run --config workflow.yaml events.json

  # Record events for regression testing
  fi-fhir workflow record -c workflow.yaml -o recordings.json events.json

  # Replay recordings after workflow changes
  fi-fhir workflow replay -c workflow_v2.yaml -d recordings.json

  # Simulate without side effects
  fi-fhir workflow simulate -c workflow.yaml -v events.json

  # Generate workflow from natural language (requires LLM)
  fi-fhir workflow generate "Route critical labs to pager system"

  # Explain what a workflow does in plain English (requires LLM)
  fi-fhir workflow explain workflow.yaml

  # Generate CEL expression from natural language (requires LLM)
  fi-fhir workflow cel "patient is over 65 and has a critical lab result"`)
}

// runConfig handles the config command and its subcommands.
func runConfig(args []string) error {
	if len(args) == 0 {
		printConfigUsage()
		return nil
	}

	switch args[0] {
	case "show":
		return runConfigShow(args[1:])
	case "validate":
		return runConfigValidate(args[1:])
	case "env":
		return runConfigEnv(args[1:])
	case "init":
		return runConfigInit(args[1:])
	case "help", "--help", "-h":
		printConfigUsage()
		return nil
	default:
		return fmt.Errorf("unknown config subcommand: %s", args[0])
	}
}

var (
	marshalConfigYAML = marshalYAML
	marshalConfigJSON = func(v interface{}) ([]byte, error) {
		return json.MarshalIndent(v, "", "  ")
	}
)

func runConfigShow(args []string) error {
	var (
		configPath = ""
		format     = "yaml"
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-c", "--config":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a file path")
			}
			i++
			configPath = args[i]
		case "-f", "--format":
			if i+1 >= len(args) {
				return fmt.Errorf("--format requires a value")
			}
			i++
			format = args[i]
		case "-h", "--help":
			printConfigShowUsage()
			return nil
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			if configPath == "" {
				configPath = args[i]
			}
		}
	}

	// Load config (or defaults if no path)
	var cfg *config.Config
	var err error
	if configPath != "" {
		cfg, err = config.LoadWithSecrets(configPath)
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
	} else {
		cfg = config.Default()
		cfg.ApplyEnv()
	}

	// Output in requested format
	switch format {
	case "yaml":
		output, err := marshalConfigYAML(cfg)
		if err != nil {
			return fmt.Errorf("failed to marshal config: %w", err)
		}
		fmt.Println(string(output))
	case "json":
		output, err := marshalConfigJSON(cfg)
		if err != nil {
			return fmt.Errorf("failed to marshal config: %w", err)
		}
		fmt.Println(string(output))
	default:
		return fmt.Errorf("unknown format: %s (use yaml or json)", format)
	}

	return nil
}

func runConfigValidate(args []string) error {
	var configPath string

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			printConfigValidateUsage()
			return nil
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			configPath = args[i]
		}
	}

	if configPath == "" {
		return fmt.Errorf("config file path required")
	}

	cfg, err := config.LoadFromFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	errors := cfg.Validate()
	if len(errors) > 0 {
		fmt.Fprintf(os.Stderr, "Configuration validation failed:\n")
		for _, e := range errors {
			fmt.Fprintf(os.Stderr, "  - %v\n", e)
		}
		return fmt.Errorf("validation failed with %d error(s)", len(errors))
	}

	fmt.Printf("Configuration %s is valid.\n", configPath)
	return nil
}

func runConfigEnv(args []string) error {
	var (
		format  = "list"
		section = ""
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-f", "--format":
			if i+1 >= len(args) {
				return fmt.Errorf("--format requires a value")
			}
			i++
			format = args[i]
		case "-s", "--section":
			if i+1 >= len(args) {
				return fmt.Errorf("--section requires a value")
			}
			i++
			section = args[i]
		case "-h", "--help":
			printConfigEnvUsage()
			return nil
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
		}
	}

	// Define all environment variables
	envVars := []struct {
		section     string
		name        string
		description string
		defaultVal  string
	}{
		// Server
		{"server", "FI_FHIR_SERVER_HOST", "HTTP server bind address", "0.0.0.0"},
		{"server", "FI_FHIR_SERVER_PORT", "HTTP server port", "8080"},
		{"server", "FI_FHIR_SERVER_READ_TIMEOUT", "HTTP read timeout", "30s"},
		{"server", "FI_FHIR_SERVER_WRITE_TIMEOUT", "HTTP write timeout", "30s"},
		{"server", "FI_FHIR_SERVER_SHUTDOWN_TIMEOUT", "Graceful shutdown timeout", "10s"},
		{"server", "FI_FHIR_SERVER_TLS_CERT_FILE", "TLS certificate file path", ""},
		{"server", "FI_FHIR_SERVER_TLS_KEY_FILE", "TLS key file path", ""},

		// Workflow
		{"workflow", "FI_FHIR_WORKFLOW_CONFIG_PATH", "Workflow configuration file path", ""},
		{"workflow", "FI_FHIR_WORKFLOW_DRY_RUN", "Enable dry-run mode (no actions executed)", "false"},
		{"workflow", "FI_FHIR_WORKFLOW_MAX_CONCURRENCY", "Maximum concurrent action executions", "10"},
		{"workflow", "FI_FHIR_WORKFLOW_ACTION_TIMEOUT", "Timeout for individual actions", "30s"},
		{"workflow", "FI_FHIR_WORKFLOW_RETRY_MAX_ATTEMPTS", "Maximum retry attempts for failed actions", "3"},
		{"workflow", "FI_FHIR_WORKFLOW_RETRY_INITIAL_WAIT", "Initial wait between retries", "1s"},
		{"workflow", "FI_FHIR_WORKFLOW_RETRY_MAX_WAIT", "Maximum wait between retries", "30s"},
		{"workflow", "FI_FHIR_WORKFLOW_DLQ_ENABLED", "Enable dead letter queue for failed events", "true"},
		{"workflow", "FI_FHIR_WORKFLOW_DLQ_MAX_SIZE", "Maximum DLQ size", "10000"},

		// FHIR
		{"fhir", "FI_FHIR_FHIR_BASE_URL", "FHIR server base URL", ""},
		{"fhir", "FI_FHIR_FHIR_SERVER_URL", "Deprecated alias of FI_FHIR_FHIR_BASE_URL", ""},
		{"fhir", "FI_FHIR_FHIR_TIMEOUT", "FHIR request timeout", "30s"},
		{"fhir", "FI_FHIR_FHIR_AUTH_TYPE", "Authentication type (none, basic, bearer, oauth2)", "none"},
		{"fhir", "FI_FHIR_FHIR_USERNAME", "Basic auth username", ""},
		{"fhir", "FI_FHIR_FHIR_PASSWORD", "Basic auth password (use ${secret:KEY} for secrets)", ""},
		{"fhir", "FI_FHIR_FHIR_BEARER_TOKEN", "Bearer token (use ${secret:KEY} for secrets)", ""},
		{"fhir", "FI_FHIR_FHIR_OAUTH2_TOKEN_URL", "OAuth2 token endpoint URL", ""},
		{"fhir", "FI_FHIR_FHIR_OAUTH2_CLIENT_ID", "OAuth2 client ID", ""},
		{"fhir", "FI_FHIR_FHIR_OAUTH2_CLIENT_SECRET", "OAuth2 client secret (use ${secret:KEY})", ""},

		// Terminology
		{"terminology", "FI_FHIR_TERMINOLOGY_DB_URL", "PostgreSQL connection string for terminology database", ""},
		{"terminology", "FI_FHIR_TERMINOLOGY_PINS", "Terminology version pins (e.g. \"loinc=2.77,icd10cm=FY2024\")", ""},
		{"terminology", "FI_FHIR_TERMINOLOGY_POLICY", "Pin enforcement policy (pass, warn, error)", "warn"},
		{"terminology", "FI_FHIR_TERMINOLOGY_AUTOROUTE_SWEEP_INTERVAL", "Pending autoroute expiry sweep cadence (0 disables)", "15m"},
		{"terminology", "FI_FHIR_TERMINOLOGY_AUTOROUTE_NOTIFY_WEBHOOK", "Webhook URL for pending autoroute review notifications (empty disables)", ""},
		{"terminology", "FI_FHIR_TERMINOLOGY_AUTOROUTE_NOTIFY_INTERVAL", "Review notification scan cadence", "15m"},
		{"terminology", "FI_FHIR_TERMINOLOGY_AUTOROUTE_NOTIFY_MIN_CONFIDENCE", "Confidence floor for review notifications", "0.90"},
		{"terminology", "FI_FHIR_TERMINOLOGY_AUTOROUTE_NOTIFY_TIMEOUT", "Per-attempt webhook delivery timeout", "5s"},

		// Database
		{"database", "FI_FHIR_DATABASE_DRIVER", "Database driver (postgres, mysql, sqlite)", "postgres"},
		{"database", "FI_FHIR_DATABASE_HOST", "Database host", ""},
		{"database", "FI_FHIR_DATABASE_PORT", "Database port", "5432"},
		{"database", "FI_FHIR_DATABASE_NAME", "Database name", ""},
		{"database", "FI_FHIR_DATABASE_USERNAME", "Database username", ""},
		{"database", "FI_FHIR_DATABASE_PASSWORD", "Database password (use ${secret:KEY})", ""},
		{"database", "FI_FHIR_DATABASE_SSL_MODE", "SSL mode (disable, require, verify-full)", "require"},
		{"database", "FI_FHIR_DATABASE_MAX_OPEN_CONNS", "Maximum open connections", "25"},
		{"database", "FI_FHIR_DATABASE_MAX_IDLE_CONNS", "Maximum idle connections", "5"},
		{"database", "FI_FHIR_DATABASE_CONN_MAX_LIFETIME", "Connection maximum lifetime", "5m"},

		// Queue
		{"queue", "FI_FHIR_QUEUE_DRIVER", "Queue driver (kafka, rabbitmq, sqs)", "kafka"},
		{"queue", "FI_FHIR_QUEUE_BROKERS", "Comma-separated broker addresses", ""},
		{"queue", "FI_FHIR_QUEUE_USERNAME", "Queue auth username", ""},
		{"queue", "FI_FHIR_QUEUE_PASSWORD", "Queue auth password (use ${secret:KEY})", ""},
		{"queue", "FI_FHIR_QUEUE_TLS", "Enable TLS for queue connections", "false"},

		// Observability
		{"observability", "FI_FHIR_METRICS_ENABLED", "Enable Prometheus metrics endpoint", "true"},
		{"observability", "FI_FHIR_METRICS_ENDPOINT", "Metrics endpoint path", "/metrics"},
		{"observability", "FI_FHIR_METRICS_PORT", "Metrics server port", "9090"},
		{"observability", "FI_FHIR_TRACING_ENABLED", "Enable serve OTLP/HTTP tracing", "false"},
		{"observability", "FI_FHIR_TRACING_ENDPOINT", "OTLP HTTP(S) collector URL (required when enabled)", ""},
		{"observability", "FI_FHIR_TRACING_SAMPLER", "Trace sampling ratio (0.0-1.0)", "0.1"},
		{"observability", "FI_FHIR_LOG_LEVEL", "Log level (debug, info, warn, error)", "info"},
		{"observability", "FI_FHIR_LOG_FORMAT", "Log format (json, text)", "json"},

		// Secrets
		{"secrets", "FI_FHIR_SECRETS_PROVIDER", "Secrets provider (env, file, vault, aws-ssm, k8s)", "env"},
	}

	// Filter by section if specified
	if section != "" {
		var filtered []struct {
			section     string
			name        string
			description string
			defaultVal  string
		}
		for _, v := range envVars {
			if v.section == section {
				filtered = append(filtered, v)
			}
		}
		if len(filtered) == 0 {
			return fmt.Errorf("unknown section: %s (available: server, workflow, fhir, database, queue, observability, secrets)", section)
		}
		envVars = filtered
	}

	// Output based on format
	switch format {
	case "list":
		currentSection := ""
		for _, v := range envVars {
			if v.section != currentSection {
				if currentSection != "" {
					fmt.Println()
				}
				currentSection = v.section
				fmt.Printf("# %s\n", strings.ToUpper(currentSection))
			}
			if v.defaultVal != "" {
				fmt.Printf("%-45s # %s (default: %s)\n", v.name+"=", v.description, v.defaultVal)
			} else {
				fmt.Printf("%-45s # %s\n", v.name+"=", v.description)
			}
		}

	case "export":
		for _, v := range envVars {
			if v.defaultVal != "" {
				fmt.Printf("export %s=%q\n", v.name, v.defaultVal)
			} else {
				fmt.Printf("# export %s=\"\"\n", v.name)
			}
		}

	case "markdown":
		fmt.Println("| Variable | Description | Default |")
		fmt.Println("|----------|-------------|---------|")
		for _, v := range envVars {
			def := v.defaultVal
			if def == "" {
				def = "-"
			}
			fmt.Printf("| `%s` | %s | `%s` |\n", v.name, v.description, def)
		}

	default:
		return fmt.Errorf("unknown format: %s (use list, export, or markdown)", format)
	}

	return nil
}

func runConfigInit(args []string) error {
	var (
		outputPath = "config.yaml"
		minimal    = false
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-o", "--output":
			if i+1 >= len(args) {
				return fmt.Errorf("--output requires a file path")
			}
			i++
			outputPath = args[i]
		case "-m", "--minimal":
			minimal = true
		case "-h", "--help":
			printConfigInitUsage()
			return nil
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
		}
	}

	// Check if file already exists
	if _, err := os.Stat(outputPath); err == nil {
		return fmt.Errorf("file %s already exists (use different path with -o)", outputPath)
	}

	var content string
	if minimal {
		content = `# fi-fhir minimal configuration
# Full reference: fi-fhir config env

server:
  port: 8080

workflow:
  config_path: workflow.yaml

observability:
  log_level: info
`
	} else {
		content = `# fi-fhir configuration
# Generated by: fi-fhir config init
# Full reference: fi-fhir config env

server:
  host: "0.0.0.0"
  port: 8080
  read_timeout: 30s
  write_timeout: 30s
  shutdown_timeout: 10s
  # tls_cert_file: /path/to/cert.pem
  # tls_key_file: /path/to/key.pem

workflow:
  config_path: workflow.yaml
  dry_run: false
  max_concurrency: 10
  action_timeout: 30s
  retry_max_attempts: 3
  retry_initial_wait: 1s
  retry_max_wait: 30s
  dlq_enabled: true
  dlq_max_size: 10000

fhir:
  # base_url: https://fhir.example.com/r4
  timeout: 30s
  auth_type: none  # none, basic, bearer, oauth2
  # For basic auth:
  # username: user
  # password: ${secret:FHIR_PASSWORD}
  # For bearer:
  # bearer_token: ${secret:FHIR_TOKEN}
  # For OAuth2:
  # oauth2:
  #   token_url: https://auth.example.com/token
  #   client_id: your-client-id
  #   client_secret: ${secret:OAUTH_CLIENT_SECRET}
  #   scopes:
  #     - system/*.read
  #     - system/*.write

database:
  driver: postgres  # postgres, mysql, sqlite
  # host: localhost
  # port: 5432
  # database: fi_fhir
  # username: app
  # password: ${secret:DATABASE_PASSWORD}
  ssl_mode: require
  max_open_conns: 25
  max_idle_conns: 5
  conn_max_lifetime: 5m

queue:
  driver: kafka  # kafka, rabbitmq, sqs
  # brokers:
  #   - localhost:9092
  # username: ""
  # password: ${secret:QUEUE_PASSWORD}
  tls: false
  options: {}

observability:
  metrics_enabled: true
  metrics_endpoint: /metrics
  metrics_port: 9090
  tracing_enabled: false
  # tracing_endpoint: http://jaeger:4318/v1/traces
  tracing_sampler: 0.1
  log_level: info
  log_format: json

secrets:
  provider: env  # env, file, vault, aws-ssm, k8s
  options: {}
  # For file provider:
  # options:
  #   path: /run/secrets
  # For env provider with prefix:
  # options:
  #   prefix: APP_SECRET_
`
	}

	if err := os.WriteFile(outputPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}

	fmt.Printf("Created %s\n", outputPath)
	fmt.Println("\nNext steps:")
	fmt.Println("  1. Edit the configuration file with your settings")
	fmt.Println("  2. Validate: fi-fhir config validate " + outputPath)
	fmt.Println("  3. View effective config: fi-fhir config show -c " + outputPath)

	return nil
}

// marshalYAML marshals config to YAML format (simple implementation)
func marshalYAML(cfg *config.Config) ([]byte, error) {
	// Use JSON as intermediate since we already have JSON tags
	jsonData, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}

	var data map[string]interface{}
	if err := json.Unmarshal(jsonData, &data); err != nil {
		return nil, err
	}

	// Simple YAML output (for a full implementation, use yaml.Marshal)
	return json.MarshalIndent(data, "", "  ")
}

func printConfigUsage() {
	fmt.Println(`fi-fhir config - Configuration management

Usage:
  fi-fhir config <subcommand> [options]

Subcommands:
  show        Show effective configuration
  validate    Validate configuration file
  env         List available environment variables
  init        Generate sample configuration file

Examples:
  # Show default configuration
  fi-fhir config show

  # Show configuration from file with env overrides
  fi-fhir config show -c config.yaml

  # Validate configuration file
  fi-fhir config validate config.yaml

  # List all environment variables
  fi-fhir config env

  # Generate environment variable export script
  fi-fhir config env -f export > .env

  # Generate sample config file
  fi-fhir config init -o config.yaml`)
}

func printConfigShowUsage() {
	fmt.Println(`fi-fhir config show - Show effective configuration

Usage:
  fi-fhir config show [options] [config-file]

Options:
  -c, --config <file>   Configuration file to load
  -f, --format <fmt>    Output format: yaml, json (default: yaml)
  -h, --help            Show this help message

Description:
  Shows the effective configuration after applying:
  1. Default values
  2. Config file settings (if provided)
  3. Environment variable overrides
  4. Secret resolution

Examples:
  # Show defaults with env overrides
  fi-fhir config show

  # Show config from file
  fi-fhir config show -c config.yaml

  # Output as JSON
  fi-fhir config show -c config.yaml -f json`)
}

func printConfigValidateUsage() {
	fmt.Println(`fi-fhir config validate - Validate configuration file

Usage:
  fi-fhir config validate <config-file>

Options:
  -h, --help            Show this help message

Description:
  Validates a configuration file for:
  - YAML syntax
  - Required fields
  - Valid enum values (drivers, auth types, log levels)
  - Value constraints (ports, timeouts, sampler rates)

Examples:
  fi-fhir config validate config.yaml`)
}

func printConfigEnvUsage() {
	fmt.Println(`fi-fhir config env - List environment variables

Usage:
  fi-fhir config env [options]

Options:
  -f, --format <fmt>    Output format: list, export, markdown (default: list)
  -s, --section <name>  Filter by section (server, workflow, fhir, database, queue, observability, secrets)
  -h, --help            Show this help message

Description:
  Lists all environment variables that can be used to configure fi-fhir.
  Environment variables override config file settings.

Output Formats:
  list      Human-readable list with comments (default)
  export    Shell export statements for .env files
  markdown  Markdown table for documentation

Examples:
  # List all variables
  fi-fhir config env

  # Show only database variables
  fi-fhir config env -s database

  # Generate .env template
  fi-fhir config env -f export > .env.template

  # Generate documentation
  fi-fhir config env -f markdown >> docs/configuration.md`)
}

func printConfigInitUsage() {
	fmt.Println(`fi-fhir config init - Generate sample configuration

Usage:
  fi-fhir config init [options]

Options:
  -o, --output <file>   Output file path (default: config.yaml)
  -m, --minimal         Generate minimal config (defaults only)
  -h, --help            Show this help message

Description:
  Generates a sample configuration file with all options documented.
  The generated file includes comments explaining each setting.

Examples:
  # Generate full config with comments
  fi-fhir config init

  # Generate to specific path
  fi-fhir config init -o /etc/fi-fhir/config.yaml

  # Generate minimal config
  fi-fhir config init -m -o minimal.yaml`)
}

// --- Subscription Commands ---

func runSubscription(args []string) error {
	if len(args) == 0 {
		printSubscriptionUsage()
		return nil
	}

	switch args[0] {
	case "list":
		return runSubscriptionList(args[1:])
	case "status":
		return runSubscriptionStatus(args[1:])
	case "create":
		return runSubscriptionCreate(args[1:])
	case "delete":
		return runSubscriptionDelete(args[1:])
	case "pause":
		return runSubscriptionPauseResume(args[1:], true)
	case "resume":
		return runSubscriptionPauseResume(args[1:], false)
	case "serve":
		return runSubscriptionServe(args[1:])
	case "validate":
		return runSubscriptionValidate(args[1:])
	case "test":
		return runSubscriptionTest(args[1:])
	case "help", "--help", "-h":
		printSubscriptionUsage()
		return nil
	default:
		return fmt.Errorf("unknown subscription command: %s", args[0])
	}
}

func printSubscriptionUsage() {
	fmt.Println(`fi-fhir subscription - Manage FHIR R4 Subscriptions

Bidirectional FHIR integration: receive events FROM FHIR servers via subscriptions.

Usage:
  fi-fhir subscription <command> [arguments]

Commands:
  list      List configured subscriptions
  status    Show subscription status
  create    Create a subscription on a FHIR server
  delete    Delete a subscription from a FHIR server
  pause     Pause a subscription (set status to off)
  resume    Resume a paused subscription
  serve     Start notification receiver server
  validate  Validate subscription configuration
  test      Test subscription endpoint with sample notification
  help      Show this help message

Examples:
  # List configured subscriptions
  fi-fhir subscription list --config subscriptions.yaml

  # Create subscription on FHIR server
  fi-fhir subscription create --config subscriptions.yaml --name patient_changes

  # Start notification receiver with workflow
  fi-fhir subscription serve --subscriptions subscriptions.yaml --workflow workflow.yaml

  # Validate subscription configuration
  fi-fhir subscription validate subscriptions.yaml

For more information, see: docs/planning/FHIR-SUBSCRIPTIONS.md`)
}

func runSubscriptionList(args []string) error {
	var configPath string

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--help", "-h":
			printSubscriptionListUsage()
			return nil
		default:
			if configPath == "" && !strings.HasPrefix(args[i], "-") {
				configPath = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("configuration file required")
	}

	config, err := subscription.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	fmt.Printf("Configured Subscriptions (%d):\n\n", len(config.Subscriptions))
	for _, sub := range config.Subscriptions {
		fmt.Printf("  Name:        %s\n", sub.Name)
		if sub.Description != "" {
			fmt.Printf("  Description: %s\n", sub.Description)
		}
		fmt.Printf("  Server:      %s\n", sub.Server)
		fmt.Printf("  Criteria:    %s\n", sub.Criteria)
		fmt.Printf("  Endpoint:    %s\n", sub.Channel.Endpoint)
		fmt.Println()
	}

	return nil
}

func printSubscriptionListUsage() {
	fmt.Println(`fi-fhir subscription list - List configured subscriptions

Usage:
  fi-fhir subscription list [options] [config-file]

Options:
  -c, --config <file>   Subscriptions configuration file
  -h, --help            Show this help message

Examples:
  fi-fhir subscription list subscriptions.yaml
  fi-fhir subscription list --config /etc/fi-fhir/subscriptions.yaml`)
}

func runSubscriptionStatus(args []string) error {
	var (
		configPath string
		name       string
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--name", "-n":
			if i+1 >= len(args) {
				return fmt.Errorf("--name requires a value")
			}
			i++
			name = args[i]
		case "--help", "-h":
			fmt.Println("Usage: fi-fhir subscription status --config <file> --name <subscription>")
			return nil
		default:
			if name == "" && !strings.HasPrefix(args[i], "-") {
				name = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}
	if name == "" {
		return fmt.Errorf("subscription name is required")
	}

	config, err := subscription.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Find subscription
	var subDef *subscription.SubscriptionDefinition
	for i := range config.Subscriptions {
		if config.Subscriptions[i].Name == name {
			subDef = &config.Subscriptions[i]
			break
		}
	}

	if subDef == nil {
		return fmt.Errorf("subscription %q not found", name)
	}

	// Create client and query status
	var auth subscription.AuthProvider
	if subDef.Auth.Token != "" {
		auth = &subscription.StaticTokenAuth{Token: subDef.Auth.Token}
	}

	client, err := subscription.NewClient(&subscription.ClientConfig{
		FHIREndpoint: subDef.Server,
		AuthProvider: auth,
	})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}

	// List subscriptions on server
	subs, err := client.List(context.Background())
	if err != nil {
		return fmt.Errorf("list subscriptions: %w", err)
	}

	fmt.Printf("Subscription: %s\n", name)
	fmt.Printf("Server:       %s\n", subDef.Server)
	fmt.Printf("Criteria:     %s\n", subDef.Criteria)
	fmt.Printf("Endpoint:     %s\n", subDef.Channel.Endpoint)
	fmt.Println()

	// Find matching subscription on server
	found := false
	for _, sub := range subs {
		if sub.Channel.Endpoint == subDef.Channel.Endpoint {
			fmt.Printf("Server Status:\n")
			fmt.Printf("  ID:     %s\n", sub.ID)
			fmt.Printf("  Status: %s\n", sub.Status)
			if sub.Error != "" {
				fmt.Printf("  Error:  %s\n", sub.Error)
			}
			found = true
			break
		}
	}

	if !found {
		fmt.Println("Server Status: NOT REGISTERED")
		fmt.Println("  Run 'fi-fhir subscription create' to register")
	}

	return nil
}

func runSubscriptionCreate(args []string) error {
	var (
		configPath string
		name       string
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--name", "-n":
			if i+1 >= len(args) {
				return fmt.Errorf("--name requires a value")
			}
			i++
			name = args[i]
		case "--help", "-h":
			fmt.Println("Usage: fi-fhir subscription create --config <file> --name <subscription>")
			return nil
		default:
			if name == "" && !strings.HasPrefix(args[i], "-") {
				name = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}
	if name == "" {
		return fmt.Errorf("subscription name is required")
	}

	config, err := subscription.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Find subscription
	var subDef *subscription.SubscriptionDefinition
	for i := range config.Subscriptions {
		if config.Subscriptions[i].Name == name {
			subDef = &config.Subscriptions[i]
			break
		}
	}

	if subDef == nil {
		return fmt.Errorf("subscription %q not found in config", name)
	}

	// Create client
	var auth subscription.AuthProvider
	if subDef.Auth.Token != "" {
		auth = &subscription.StaticTokenAuth{Token: subDef.Auth.Token}
	}

	client, err := subscription.NewClient(&subscription.ClientConfig{
		FHIREndpoint: subDef.Server,
		AuthProvider: auth,
	})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}

	// Create subscription
	sub := &subscription.Subscription{
		Status:   subscription.StatusRequested,
		Reason:   subDef.Description,
		Criteria: subDef.Criteria,
		Channel: subscription.Channel{
			Type:     subscription.ChannelRestHook,
			Endpoint: subDef.Channel.Endpoint,
			Payload:  subDef.Channel.Payload,
			Header:   subDef.Channel.Headers,
		},
	}

	created, err := client.Create(context.Background(), sub)
	if err != nil {
		return fmt.Errorf("create subscription: %w", err)
	}

	fmt.Printf("Subscription created successfully!\n")
	fmt.Printf("  ID:       %s\n", created.ID)
	fmt.Printf("  Status:   %s\n", created.Status)
	fmt.Printf("  Criteria: %s\n", created.Criteria)
	fmt.Printf("  Endpoint: %s\n", created.Channel.Endpoint)

	return nil
}

func runSubscriptionDelete(args []string) error {
	var (
		configPath     string
		name           string
		subscriptionID string
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--name", "-n":
			if i+1 >= len(args) {
				return fmt.Errorf("--name requires a value")
			}
			i++
			name = args[i]
		case "--id":
			if i+1 >= len(args) {
				return fmt.Errorf("--id requires a value")
			}
			i++
			subscriptionID = args[i]
		case "--help", "-h":
			fmt.Println("Usage: fi-fhir subscription delete --config <file> --name <subscription> --id <sub-id>")
			return nil
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}
	if name == "" {
		return fmt.Errorf("--name is required")
	}
	if subscriptionID == "" {
		return fmt.Errorf("--id is required")
	}

	config, err := subscription.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Find subscription
	var subDef *subscription.SubscriptionDefinition
	for i := range config.Subscriptions {
		if config.Subscriptions[i].Name == name {
			subDef = &config.Subscriptions[i]
			break
		}
	}

	if subDef == nil {
		return fmt.Errorf("subscription %q not found in config", name)
	}

	// Create client
	var auth subscription.AuthProvider
	if subDef.Auth.Token != "" {
		auth = &subscription.StaticTokenAuth{Token: subDef.Auth.Token}
	}

	client, err := subscription.NewClient(&subscription.ClientConfig{
		FHIREndpoint: subDef.Server,
		AuthProvider: auth,
	})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}

	if err := client.Delete(context.Background(), subscriptionID); err != nil {
		return fmt.Errorf("delete subscription: %w", err)
	}

	fmt.Printf("Subscription %s deleted successfully\n", subscriptionID)
	return nil
}

func runSubscriptionPauseResume(args []string, pause bool) error {
	var (
		configPath     string
		name           string
		subscriptionID string
	)

	action := "resume"
	if pause {
		action = "pause"
	}

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--name", "-n":
			if i+1 >= len(args) {
				return fmt.Errorf("--name requires a value")
			}
			i++
			name = args[i]
		case "--id":
			if i+1 >= len(args) {
				return fmt.Errorf("--id requires a value")
			}
			i++
			subscriptionID = args[i]
		case "--help", "-h":
			fmt.Printf("Usage: fi-fhir subscription %s --config <file> --name <subscription> --id <sub-id>\n", action)
			return nil
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}
	if name == "" {
		return fmt.Errorf("--name is required")
	}
	if subscriptionID == "" {
		return fmt.Errorf("--id is required")
	}

	config, err := subscription.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Find subscription
	var subDef *subscription.SubscriptionDefinition
	for i := range config.Subscriptions {
		if config.Subscriptions[i].Name == name {
			subDef = &config.Subscriptions[i]
			break
		}
	}

	if subDef == nil {
		return fmt.Errorf("subscription %q not found in config", name)
	}

	// Create client
	var auth subscription.AuthProvider
	if subDef.Auth.Token != "" {
		auth = &subscription.StaticTokenAuth{Token: subDef.Auth.Token}
	}

	client, err := subscription.NewClient(&subscription.ClientConfig{
		FHIREndpoint: subDef.Server,
		AuthProvider: auth,
	})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}

	if pause {
		err = client.Pause(context.Background(), subscriptionID)
	} else {
		err = client.Resume(context.Background(), subscriptionID)
	}

	if err != nil {
		return fmt.Errorf("%s subscription: %w", action, err)
	}

	fmt.Printf("Subscription %s %sd successfully\n", subscriptionID, action)
	return nil
}

func runSubscriptionServe(args []string) error {
	var (
		subscriptionsPath string
		workflowPath      string
		configPath        string
		host              string
		port              int
		portSet           bool
		certFile          string
		keyFile           string
		dryRun            bool
	)

	port = 8081 // default

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--subscriptions", "-s":
			if i+1 >= len(args) {
				return fmt.Errorf("--subscriptions requires a value")
			}
			i++
			subscriptionsPath = args[i]
		case "--workflow", "-w":
			if i+1 >= len(args) {
				return fmt.Errorf("--workflow requires a value")
			}
			i++
			workflowPath = args[i]
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--host":
			if i+1 >= len(args) {
				return fmt.Errorf("--host requires a value")
			}
			i++
			host = args[i]
		case "--port", "-p":
			if i+1 >= len(args) {
				return fmt.Errorf("--port requires a value")
			}
			i++
			var err error
			port, err = strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("invalid port: %s", args[i])
			}
			portSet = true
		case "--cert":
			if i+1 >= len(args) {
				return fmt.Errorf("--cert requires a value")
			}
			i++
			certFile = args[i]
		case "--key":
			if i+1 >= len(args) {
				return fmt.Errorf("--key requires a value")
			}
			i++
			keyFile = args[i]
		case "--dry-run":
			dryRun = true
		case "--help", "-h":
			printSubscriptionServeUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
			return fmt.Errorf("unexpected arg: %s", args[i])
		}
	}

	if subscriptionsPath == "" {
		return fmt.Errorf("--subscriptions is required")
	}

	fullConfig, err := subscription.LoadFullConfig(subscriptionsPath, configPath)
	if err != nil {
		return fmt.Errorf("load subscription config: %w", err)
	}

	// Create event router
	var router subscription.EventRouter

	if workflowPath != "" {
		// Load workflow
		wfConfig, err := workflow.LoadWorkflow(workflowPath)
		if err != nil {
			return fmt.Errorf("load workflow: %w", err)
		}

		engine, err := workflow.NewEngine(wfConfig)
		if err != nil {
			return fmt.Errorf("create workflow engine: %w", err)
		}
		router = subscription.NewWorkflowRouter(engine)
		fmt.Printf("Loaded workflow: %s\n", wfConfig.Name)
	} else {
		// Use logging router
		router = subscription.NewCallbackRouter(func(ctx context.Context, event interface{}) error {
			data, _ := json.MarshalIndent(event, "", "  ")
			fmt.Printf("Event received:\n%s\n", string(data))
			return nil
		})
		fmt.Println("No workflow specified, using logging router")
	}

	pathPrefix := fullConfig.Receiver.PathPrefix
	if pathPrefix == "" {
		pathPrefix = "/fhir/notify"
	}
	if !strings.HasPrefix(pathPrefix, "/") {
		pathPrefix = "/" + pathPrefix
	}

	receiverOpts := &subscription.ReceiverOptions{
		PathPrefix:     pathPrefix,
		MaxBundleSize:  fullConfig.Receiver.MaxBundleSize,
		AllowedSources: fullConfig.Receiver.AllowedSources,
		VerifySource:   fullConfig.Receiver.VerifySource,
	}

	receiver := subscription.NewReceiver(router, receiverOpts)

	// Register subscriptions
	for _, sub := range fullConfig.Subscriptions {
		receiver.RegisterSubscription(&subscription.SubscriptionConfig{
			Name:         sub.Name,
			EventMapping: sub.Mapping,
		})
		fmt.Printf("Registered subscription: %s\n", sub.Name)
	}

	// Create server
	if host == "" {
		host = fullConfig.Receiver.Host
	}
	if host == "" {
		host = "0.0.0.0"
	}
	if !portSet {
		port = fullConfig.Receiver.Port
	}
	if port == 0 {
		port = 8081
	}

	tlsCert := certFile
	tlsKey := keyFile
	if tlsCert == "" && tlsKey == "" && fullConfig.Receiver.TLS.Enabled {
		tlsCert = fullConfig.Receiver.TLS.CertFile
		tlsKey = fullConfig.Receiver.TLS.KeyFile
	}
	if (tlsCert == "") != (tlsKey == "") {
		return fmt.Errorf("both TLS cert and key are required (use --cert/--key or set subscription_receiver.tls)")
	}

	if dryRun {
		fmt.Println("Dry-run: subscription receiver config")
		fmt.Printf("  Subscriptions: %s (%d)\n", subscriptionsPath, len(fullConfig.Subscriptions))
		if configPath != "" {
			fmt.Printf("  Config: %s\n", configPath)
		}
		fmt.Printf("  Bind: %s:%d\n", host, port)
		fmt.Printf("  Path prefix: %s\n", pathPrefix)
		fmt.Printf("  Max bundle size: %d\n", receiverOpts.MaxBundleSize)
		fmt.Printf("  Verify source: %v\n", receiverOpts.VerifySource)
		if tlsCert != "" && tlsKey != "" {
			fmt.Printf("  TLS: enabled (cert=%s key=%s)\n", tlsCert, tlsKey)
		} else {
			fmt.Printf("  TLS: disabled\n")
		}
		if workflowPath != "" {
			fmt.Printf("  Workflow: %s\n", workflowPath)
		} else {
			fmt.Printf("  Workflow: (none)\n")
		}
		return nil
	}

	server := subscription.NewServer(receiver, &subscription.ServerConfig{
		Host: host,
		Port: port,
	})

	// Setup signal handling
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigChan)
	shutdownCh := make(chan struct{})
	defer close(shutdownCh)

	go func() {
		select {
		case <-sigChan:
		case <-shutdownCh:
			return
		}
		fmt.Println("\nShutting down...")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx) // Graceful shutdown in signal handler
	}()

	fmt.Printf("Starting subscription receiver on %s:%d\n", host, port)
	fmt.Printf("Notification endpoint: http://%s:%d%s/<subscription>\n", host, port, pathPrefix)

	var serveErr error
	if tlsCert != "" && tlsKey != "" {
		fmt.Println("TLS enabled")
		serveErr = server.Start(tlsCert, tlsKey)
	} else {
		fmt.Println("WARNING: TLS not enabled. Use --cert and --key for production.")
		serveErr = server.Start("", "")
	}

	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}

	return nil
}

func printSubscriptionServeUsage() {
	fmt.Println(`fi-fhir subscription serve - Start notification receiver server

Usage:
  fi-fhir subscription serve [options]

Options:
  -s, --subscriptions <file>  Subscriptions configuration file (required)
  -w, --workflow <file>       Workflow configuration for event routing
  -c, --config <file>         Application configuration file
      --host <host>           Bind address (default: 0.0.0.0)
  -p, --port <port>           Listen port (default: 8081)
      --cert <file>           TLS certificate file
      --key <file>            TLS key file
      --dry-run               Print effective receiver config and exit
  -h, --help                  Show this help message

Description:
  Starts an HTTP server that receives FHIR subscription notifications.
  Notifications are mapped to canonical events and routed through the
  workflow engine for processing.

Examples:
  # Start with workflow routing
  fi-fhir subscription serve \
    --subscriptions subscriptions.yaml \
    --workflow workflow.yaml

  # Start with TLS
  fi-fhir subscription serve \
    --subscriptions subscriptions.yaml \
    --workflow workflow.yaml \
    --cert /etc/fi-fhir/tls/cert.pem \
    --key /etc/fi-fhir/tls/key.pem

  # Start on custom port
  fi-fhir subscription serve \
    --subscriptions subscriptions.yaml \
    --port 9090`)
}

func runSubscriptionValidate(args []string) error {
	var configPath string

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--help", "-h":
			fmt.Println("Usage: fi-fhir subscription validate <config-file>")
			return nil
		default:
			if configPath == "" && !strings.HasPrefix(args[i], "-") {
				configPath = args[i]
			}
		}
	}

	if configPath == "" {
		return fmt.Errorf("configuration file required")
	}

	config, err := subscription.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	fmt.Printf("✓ Configuration valid\n")
	fmt.Printf("  File: %s\n", configPath)
	fmt.Printf("  Subscriptions: %d\n", len(config.Subscriptions))

	for _, sub := range config.Subscriptions {
		fmt.Printf("    - %s (%s)\n", sub.Name, sub.Criteria)
	}

	return nil
}

func runSubscriptionTest(args []string) error {
	var (
		configPath   string
		name         string
		resourceFile string
	)

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--config", "-c":
			if i+1 >= len(args) {
				return fmt.Errorf("--config requires a value")
			}
			i++
			configPath = args[i]
		case "--name", "-n":
			if i+1 >= len(args) {
				return fmt.Errorf("--name requires a value")
			}
			i++
			name = args[i]
		case "--resource", "-r":
			if i+1 >= len(args) {
				return fmt.Errorf("--resource requires a value")
			}
			i++
			resourceFile = args[i]
		case "--help", "-h":
			printSubscriptionTestUsage()
			return nil
		}
	}

	if configPath == "" {
		return fmt.Errorf("--config is required")
	}
	if name == "" {
		return fmt.Errorf("--name is required")
	}
	if resourceFile == "" {
		return fmt.Errorf("--resource is required")
	}

	// Load subscription config
	config, err := subscription.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Find subscription
	var subDef *subscription.SubscriptionDefinition
	for i := range config.Subscriptions {
		if config.Subscriptions[i].Name == name {
			subDef = &config.Subscriptions[i]
			break
		}
	}

	if subDef == nil {
		return fmt.Errorf("subscription %q not found", name)
	}

	// Load resource
	data, err := os.ReadFile(resourceFile)
	if err != nil {
		return fmt.Errorf("read resource: %w", err)
	}

	var resource map[string]interface{}
	if err := json.Unmarshal(data, &resource); err != nil {
		return fmt.Errorf("parse resource: %w", err)
	}

	// Create notification bundle
	bundle := subscription.NotificationBundle{
		ResourceType: "Bundle",
		Type:         "history",
		Entry: []subscription.NotificationEntry{
			{
				Resource: resource,
				Request: &subscription.EntryRequest{
					Method: "POST",
					URL:    fmt.Sprintf("%s/%s", resource["resourceType"], resource["id"]),
				},
			},
		},
	}

	// Map to canonical event
	mapper := subscription.NewFHIRMapper()
	events, err := mapper.MapBundle(&bundle, &subDef.Mapping)
	if err != nil {
		return fmt.Errorf("map resource: %w", err)
	}

	fmt.Printf("Test Results:\n")
	fmt.Printf("  Subscription: %s\n", name)
	fmt.Printf("  Resource: %s/%s\n", resource["resourceType"], resource["id"])
	fmt.Printf("  Events generated: %d\n\n", len(events))

	for i, event := range events {
		data, _ := json.MarshalIndent(event, "  ", "  ")
		fmt.Printf("Event %d:\n  %s\n", i+1, string(data))
	}

	return nil
}

func printSubscriptionTestUsage() {
	fmt.Println(`fi-fhir subscription test - Test subscription with sample notification

Usage:
  fi-fhir subscription test [options]

Options:
  -c, --config <file>    Subscriptions configuration file (required)
  -n, --name <name>      Subscription name to test (required)
  -r, --resource <file>  FHIR resource JSON file (required)
  -h, --help             Show this help message

Description:
  Simulates receiving a notification for the specified subscription.
  Shows how the resource would be mapped to canonical events.

Examples:
  fi-fhir subscription test \
    --config subscriptions.yaml \
    --name patient_changes \
    --resource testdata/patient.json`)
}

// =============================================================================
// Serve Command - GraphQL API Server
// =============================================================================

func runServe(args []string) error {
	var (
		host              = "0.0.0.0"
		port              = 8080
		path              = "/graphql"
		playgroundPath    = "/"
		playground        = true
		introspection     = true
		workflowPath      = ""
		maxDepth          = 10
		maxComplexity     = 1000
		timeout           = 30 * time.Second
		dryRun            = false
		temporalAddr      = os.Getenv("TEMPORAL_ADDRESS")   // default from env, e.g. "localhost:7233"
		temporalNamespace = os.Getenv("TEMPORAL_NAMESPACE") // default from env, falls back to "terminology-mapping"
	)
	if temporalNamespace == "" {
		temporalNamespace = "terminology-mapping"
	}
	portSet := false

	// Parse flags
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--host", "-H":
			if i+1 >= len(args) {
				return fmt.Errorf("--host requires a value")
			}
			i++
			host = args[i]
		case "--port", "-p":
			if i+1 >= len(args) {
				return fmt.Errorf("--port requires a value")
			}
			i++
			var err error
			port, err = strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("invalid port: %s", args[i])
			}
			portSet = true
		case "--path":
			if i+1 >= len(args) {
				return fmt.Errorf("--path requires a value")
			}
			i++
			path = args[i]
		case "--playground-path":
			if i+1 >= len(args) {
				return fmt.Errorf("--playground-path requires a value")
			}
			i++
			playgroundPath = args[i]
		case "--no-playground":
			playground = false
		case "--no-introspection":
			introspection = false
		case "--workflow", "-w":
			if i+1 >= len(args) {
				return fmt.Errorf("--workflow requires a value")
			}
			i++
			workflowPath = args[i]
		case "--max-depth":
			if i+1 >= len(args) {
				return fmt.Errorf("--max-depth requires a value")
			}
			i++
			var err error
			maxDepth, err = strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("invalid max-depth: %s", args[i])
			}
		case "--max-complexity":
			if i+1 >= len(args) {
				return fmt.Errorf("--max-complexity requires a value")
			}
			i++
			var err error
			maxComplexity, err = strconv.Atoi(args[i])
			if err != nil {
				return fmt.Errorf("invalid max-complexity: %s", args[i])
			}
		case "--timeout":
			if i+1 >= len(args) {
				return fmt.Errorf("--timeout requires a value")
			}
			i++
			var err error
			timeout, err = time.ParseDuration(args[i])
			if err != nil {
				return fmt.Errorf("invalid timeout: %s", args[i])
			}
		case "--temporal":
			if i+1 >= len(args) {
				return fmt.Errorf("--temporal requires a value")
			}
			i++
			temporalAddr = args[i]
		case "--temporal-namespace":
			if i+1 >= len(args) {
				return fmt.Errorf("--temporal-namespace requires a value")
			}
			i++
			temporalNamespace = args[i]
		case "--dry-run":
			dryRun = true
		case "--help", "-h":
			printServeUsage()
			return nil
		default:
			if len(args[i]) > 0 && args[i][0] == '-' {
				return fmt.Errorf("unknown flag: %s", args[i])
			}
		}
	}

	// Env var fallbacks for settings not overridden by CLI flags.
	if envPort := os.Getenv("FI_FHIR_SERVER_PORT"); envPort != "" && !portSet {
		if p, err := strconv.Atoi(envPort); err == nil {
			port = p
		}
	}
	if envWorkflow := os.Getenv("FI_FHIR_WORKFLOW_CONFIG_PATH"); envWorkflow != "" && workflowPath == "" {
		workflowPath = envWorkflow
	}

	var (
		loadedWorkflow *workflow.Workflow
		workflowEngine *workflow.Engine
	)

	if workflowPath != "" {
		w, err := workflow.LoadWorkflow(workflowPath)
		if err != nil {
			return fmt.Errorf("failed to load workflow: %w", err)
		}
		if errors := w.Validate(); len(errors) > 0 {
			// This runs before the structured logger exists (the deployment
			// tenant is not resolved yet) and before the server is a server, so
			// it stays a plain stderr write: it is a startup diagnostic for a
			// file the operator just passed on the command line.
			fmt.Fprintf(os.Stderr, "Workflow validation warnings:\n")
			for _, e := range errors {
				fmt.Fprintf(os.Stderr, "  - %v\n", e)
			}
		}
		engine, err := workflow.NewEngine(w)
		if err != nil {
			return fmt.Errorf("failed to create workflow engine: %w", err)
		}
		loadedWorkflow = w
		workflowEngine = engine
	}

	if dryRun {
		type workflowInfo struct {
			Path   string `json:"path"`
			Name   string `json:"name"`
			Routes int    `json:"routes"`
		}
		type serveDryRunOutput struct {
			Host              string        `json:"host"`
			Port              int           `json:"port"`
			Path              string        `json:"path"`
			PlaygroundPath    string        `json:"playground_path"`
			PlaygroundEnabled bool          `json:"playground_enabled"`
			WebSocketPath     string        `json:"websocket_path"`
			MaxDepth          int           `json:"max_depth"`
			MaxComplexity     int           `json:"max_complexity"`
			Timeout           time.Duration `json:"-"`
			TimeoutString     string        `json:"timeout"`
			Introspection     bool          `json:"introspection"`
			Workflow          *workflowInfo `json:"workflow,omitempty"`
		}

		var wf *workflowInfo
		if loadedWorkflow != nil {
			wf = &workflowInfo{
				Path:   workflowPath,
				Name:   loadedWorkflow.Name,
				Routes: len(loadedWorkflow.Routes),
			}
		}

		out := serveDryRunOutput{
			Host:              host,
			Port:              port,
			Path:              path,
			PlaygroundPath:    playgroundPath,
			PlaygroundEnabled: playground,
			WebSocketPath:     path + "/ws",
			MaxDepth:          maxDepth,
			MaxComplexity:     maxComplexity,
			Timeout:           timeout,
			TimeoutString:     timeout.String(),
			Introspection:     introspection,
			Workflow:          wf,
		}

		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to render dry-run output: %w", err)
		}
		fmt.Println(string(b))
		return nil
	}

	runtimeConfig := config.Default()
	runtimeConfig.ApplyEnv()
	if err := runtimeConfig.EnvAliasError(); err != nil {
		return err
	}
	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()
	securePreviewRuntime, err := loadServeIntegrationRuntimeFromEnv(serveCtx)
	if err != nil {
		return fmt.Errorf("configure integration runtime: %w", err)
	}
	defer func() { _ = securePreviewRuntime.Close() }()

	// ---- Structured logging (Slice 4.4d, Lane S5-C) ----
	//
	// Every line below this point is JSON on stderr, stamped with the deployment
	// tenant, at the level `observability.log_level` asks for. Those settings
	// have been parsed and validated by pkg/config since before Slice 4.1 and
	// read by nothing; this is the reader.
	//
	// The logger is built here rather than at the top of runServe because
	// `securePreviewRuntime` is where the canonical deployment tenant is
	// resolved, and a log stream whose lines are not attributable to a tenant is
	// not worth the conversion. Everything that runs before this point either
	// returns an error or prints a flag-parsing message, neither of which a log
	// aggregator sees.
	serveLog := observability.NewLogger(observability.LogConfig{
		Level:    runtimeConfig.Observability.LogLevel,
		Format:   runtimeConfig.Observability.LogFormat,
		TenantID: securePreviewRuntime.tenantID,
	})
	serveTracing, err := newServeTracing(serveCtx, runtimeConfig, securePreviewRuntime.tenantID, serveLog)
	if err != nil {
		return fmt.Errorf("configure tracing: %w", err)
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := serveTracing.Shutdown(flushCtx); err != nil {
			serveLog.Warn("trace exporter shutdown failed", observability.F(observability.FieldComponent, "tracing"))
		}
	}()
	correlationKey, err := loadTelemetryCorrelationKey()
	if err != nil {
		return fmt.Errorf("configure telemetry correlation: %w", err)
	}
	if correlationKey == nil {
		serveLog.Warn(envTelemetryCorrelationKey+" is unset: correlation_id is an unkeyed sha256 digest, reversible by dictionary for low-entropy headers",
			observability.F(observability.FieldComponent, "tracing"))
	}
	for _, messageProcessor := range securePreviewRuntime.processors {
		messageProcessor.SetObserver(processorObservation(serveLog, serveTracing, correlationKey))
	}
	for _, notice := range runtimeConfig.DeprecationNotices() {
		serveLog.Warn(notice)
	}
	warnTransportGrantWithoutControlPlaneRole(serveLog, securePreviewRuntime.configuredGraphQLPrincipals())
	warnTrustedNetworkAdmitsAnyAddress(serveLog, securePreviewRuntime.trustedNetwork)

	// Enforce terminology version pins (if configured)
	dbURL, pins, policy := loadTerminologyPinConfigFromEnv()
	if pinWarnings, err := checkTerminologyPins(context.Background(), dbURL, pins, policy); err != nil {
		return err
	} else if len(pinWarnings) > 0 {
		serveLog.Warn("terminology version pins reported warnings",
			observability.F(observability.FieldComponent, "terminology-pins"),
			observability.F(observability.FieldCount, len(pinWarnings)))
		for _, w := range pinWarnings {
			serveLog.Warn("terminology pin warning",
				observability.F(observability.FieldComponent, "terminology-pins"),
				observability.F(observability.FieldOperation, w.Phase),
				observability.F(observability.FieldStatus, w.Code),
				observability.F(observability.FieldReason, w.Message))
		}
	}

	// Build resolver options
	resolverOpts := []resolvers.ResolverOption{
		resolvers.WithVersion(version),
		resolvers.WithPreviewService(securePreviewRuntime.previewService),
	}

	// SEC-2026-09-27-1/-2 (docs/operations/SECURITY.md): what the workflow
	// debugger and exec action may run, and which FHIR servers subscription
	// management may contact, are deployment-owned. Unset is most restrictive;
	// a malformed value fails startup.
	execAllowlist, err := loadExecAllowlistFromEnv()
	if err != nil {
		return err
	}
	debugPolicy, err := loadWorkflowDebugPolicyFromEnv()
	if err != nil {
		return err
	}
	subscriptionPolicy, err := loadFHIRSubscriptionPolicyFromEnv()
	if err != nil {
		return err
	}
	resolverOpts = append(resolverOpts,
		resolvers.WithWorkflowDebugPolicy(debugPolicy),
		resolvers.WithFHIRSubscriptionPolicy(subscriptionPolicy),
	)
	serveLog.Info("workflow action allowlists configured",
		observability.F(observability.FieldComponent, "workflow-hardening"),
		observability.F(observability.FieldCount, len(execAllowlist)),
		observability.F(observability.FieldEnabled, len(debugPolicy.ExecutableActions) > 0))
	serveLog.Info("FHIR subscription destinations configured",
		observability.F(observability.FieldComponent, "fhir-subscriptions"),
		observability.F(observability.FieldCount, len(subscriptionPolicy.AllowedHosts)))
	if securePreviewRuntime.sessionStore != nil {
		resolverOpts = append(resolverOpts, resolvers.WithIntegrationSessionStore(securePreviewRuntime.sessionStore))
		serveLog.Info("integration session workspace configured",
			observability.F(observability.FieldComponent, "session-workspace"),
			observability.F(observability.FieldDriver, "postgres"))
	}

	var profileStore graphqlstore.ProfileStore
	if configuredProfileStore, err := initProfileStoreFromEnv(context.Background()); err != nil {
		serveLog.Warn("profile store disabled",
			observability.F(observability.FieldComponent, "profile-store"),
			observability.F(observability.FieldError, observability.Errf(err)))
	} else if configuredProfileStore != nil {
		profileStore = configuredProfileStore
		resolverOpts = append(resolverOpts, resolvers.WithProfileStore(profileStore))
	}
	var workflowLifecycleStore graphqlstore.WorkflowLifecycleStore
	if configuredWorkflowStore, err := initWorkflowLifecycleStoreFromEnv(context.Background()); err != nil {
		serveLog.Warn("workflow lifecycle store disabled",
			observability.F(observability.FieldComponent, "workflow-lifecycle-store"),
			observability.F(observability.FieldError, observability.Errf(err)))
	} else if configuredWorkflowStore != nil {
		workflowLifecycleStore = configuredWorkflowStore
		resolverOpts = append(resolverOpts, resolvers.WithWorkflowLifecycleStore(workflowLifecycleStore))
	}
	// The operator control plane and Integration Session publication share one
	// lifecycle catalog over the durable submission database. It is built once
	// and only when that database exists, so both stay fail-closed otherwise.
	var lifecycleCatalog *lifecycle.PostgresCatalog
	// .loom/38 C-0: the connection catalog's ledger is migrated with the other
	// control-plane ledgers; its service is built at the end of composition,
	// once the engine runtime description it labels connections against exists.
	var connectionStore *connection.PostgresStore
	operatorControlPlaneConfigured := false
	// .loom/42 E-1: the catalog hosts connection validation for the
	// definition editor (definition_authoring_runtime.go).
	definitionAuthoring, err := newDefinitionAuthoringRuntime(securePreviewRuntime.composition, serveLog)
	if err != nil {
		return err
	}
	if securePreviewRuntime.submissionDB != nil {
		lifecycleCatalog, err = lifecycle.NewPostgresCatalog(securePreviewRuntime.submissionDB, lifecycle.Config{
			ValidateConnection: definitionAuthoring.validator(),
		})
		if err != nil {
			return fmt.Errorf("configure integration lifecycle catalog: %w", err)
		}
		if err := lifecycleCatalog.Migrate(context.Background()); err != nil {
			return fmt.Errorf("migrate integration lifecycle catalog: %w", err)
		}
		operatorReads, err := operatorplane.NewPostgresReadStore(securePreviewRuntime.submissionDB)
		if err != nil {
			return fmt.Errorf("configure operator control-plane reads: %w", err)
		}
		// Slice 4.2c: the trace reads the destination provenance ledger. The
		// ledger is migrated here as the lifecycle catalog is above, because a
		// deployment without FI_FHIR_DELIVERY_IDENTITY_MODE never migrates it
		// elsewhere. This applies the destination package's existing numbered
		// set under its own advisory lock; it adds no migration.
		deliveryLedger, err := integrationdestination.NewPostgresProvenance(securePreviewRuntime.submissionDB)
		if err != nil {
			return fmt.Errorf("configure operator destination ledger reads: %w", err)
		}
		if err := deliveryLedger.Migrate(context.Background()); err != nil {
			return fmt.Errorf("migrate destination provenance ledger: %w", err)
		}
		deliveryRecovery, err := integrationdelivery.NewPostgresStore(securePreviewRuntime.submissionDB, nil)
		if err != nil {
			return fmt.Errorf("configure operator delivery recovery: %w", err)
		}
		operatorService, err := operatorplane.NewService(
			operatorReads, deliveryLedger, deliveryRecovery, lifecycleCatalog, securePreviewRuntime.tenantID,
		)
		if err != nil {
			return fmt.Errorf("configure operator control plane: %w", err)
		}
		resolverOpts = append(resolverOpts, resolvers.WithOperatorControlPlane(operatorService))
		operatorControlPlaneConfigured = true
		serveLog.Info("operator control plane configured",
			observability.F(observability.FieldComponent, "operator-control-plane"),
			observability.F(observability.FieldDriver, "postgres"))
		connectionStore, err = connection.NewPostgresStore(securePreviewRuntime.submissionDB, nil)
		if err != nil {
			return fmt.Errorf("configure connection catalog: %w", err)
		}
		if err := connectionStore.Migrate(context.Background()); err != nil {
			return fmt.Errorf("migrate connection catalog: %w", err)
		}
	}
	publicationCrypto, publicationConfigured, err := loadSessionPublicationCrypto()
	if err != nil {
		return fmt.Errorf("configure Integration Session publication: %w", err)
	}
	if publicationConfigured {
		if securePreviewRuntime.sessionStore == nil || lifecycleCatalog == nil || profileStore == nil || workflowLifecycleStore == nil {
			return fmt.Errorf("configure Integration Session publication: durable session, lifecycle, profile, and workflow stores are required")
		}
		artifactResolver, err := processor.NewRevisionResolver(
			securePreviewRuntime.tenantID,
			graphqlstore.NewArtifactRevisionLoader(profileStore, workflowLifecycleStore),
		)
		if err != nil {
			return fmt.Errorf("configure Integration Session artifact resolver: %w", err)
		}
		publicationService, err := integrationsession.NewPublicationService(
			securePreviewRuntime.sessionStore, securePreviewRuntime.tenantID,
			artifactResolver, lifecycleCatalog, publicationCrypto, nil,
		)
		if err != nil {
			return fmt.Errorf("configure Integration Session publication service: %w", err)
		}
		resolverOpts = append(resolverOpts, resolvers.WithIntegrationSessionPublication(publicationService))
		serveLog.Info("integration session publication enabled",
			observability.F(observability.FieldComponent, "session-publication"),
			observability.F(observability.FieldMode, "signed-lifecycle-promotion"))
	}
	var durableEventStore graphqlstore.EventStore
	if eventStore, err := initEventStoreFromEnv(context.Background()); err != nil {
		serveLog.Warn("event store fell back to in-memory",
			observability.F(observability.FieldComponent, "event-store"),
			observability.F(observability.FieldDriver, "memory"),
			observability.F(observability.FieldError, observability.Errf(err)))
	} else if eventStore != nil {
		durableEventStore = eventStore
		resolverOpts = append(resolverOpts, resolvers.WithStore(eventStore))
		serveLog.Info("event store configured",
			observability.F(observability.FieldComponent, "event-store"),
			observability.F(observability.FieldDriver, "postgres"))
	} else {
		serveLog.Info("event store configured",
			observability.F(observability.FieldComponent, "event-store"),
			observability.F(observability.FieldDriver, "memory"),
			observability.F(observability.FieldReason, "no database configured"))
	}

	// Load workflow engine if specified
	if workflowEngine != nil && loadedWorkflow != nil {
		resolverOpts = append(resolverOpts, resolvers.WithWorkflowEngine(workflowEngine))
		serveLog.Info("legacy workflow loaded",
			observability.F(observability.FieldComponent, "workflow-engine"),
			observability.F(observability.FieldOperation, loadedWorkflow.Name),
			observability.F(observability.FieldCount, len(loadedWorkflow.Routes)))
	}

	// Temporal client and worker (declared here, initialized below)
	var temporalClient client.Client
	var temporalWorker *termworkflow.Worker
	var autorouteEngine *autoroute.Engine
	var mappingStore *termdb.MappingStore
	var autorouteSweeper *autoroute.Sweeper
	var autorouteNotifier *autoroute.ReviewNotifier
	var retentionPurger *integrationretention.Purger

	var terminologyDB *sql.DB
	if dbURL != "" {
		// Initialize mapping store from terminology database.
		if mappingDB, err := sql.Open("postgres", dbURL); err != nil {
			serveLog.Warn("mapping store disabled",
				observability.F(observability.FieldComponent, "mapping-store"),
				observability.F(observability.FieldReason, "database connection failed"),
				observability.F(observability.FieldError, observability.Errf(err)))
		} else if err := mappingDB.Ping(); err != nil {
			serveLog.Warn("mapping store disabled",
				observability.F(observability.FieldComponent, "mapping-store"),
				observability.F(observability.FieldReason, "database ping failed"),
				observability.F(observability.FieldError, observability.Errf(err)))
			_ = mappingDB.Close()
		} else {
			terminologyDB = mappingDB
			mappingStore = termdb.NewMappingStore(mappingDB)
			resolverOpts = append(resolverOpts, resolvers.WithMappingStore(mappingStore))
		}
	}

	// ---- Observability (Slice 4.3, Lane S3-A) ----
	//
	// Before this block `/health` was a string literal, `/ready` was mounted
	// nowhere, and nothing listened on the metrics port that every checked-in
	// deployment artifact already advertises. See `.loom/40-decisions.md`
	// (2026-08-08) for the registry decision.
	observabilityMode := observability.ModeFromEnv()
	if observabilityMode.Legacy() {
		serveLog.Warn("observability mode restores pre-Slice-4.3 behaviour: literal /health, "+
			"no /ready, no metrics, process-local session fanout and notification "+
			"de-duplication; it exists for the kill-test's negative control and is not a "+
			"supported production configuration",
			observability.F(observability.FieldComponent, "observability"),
			observability.F(observability.FieldMode, "legacy"),
			observability.F(observability.FieldReason, observability.ModeEnvVar))
	}
	observabilityConfig := runtimeConfig.Observability
	serveHealth := observability.NewHealth(version, 3*time.Second)
	serveMetrics := observability.NewMetrics(version)
	resolverOpts = append(resolverOpts, resolvers.WithWorkflowDebugObserver(serveMetrics))
	// Slice 4.4a: publish the seven migration ledger versions this binary
	// expects, so two replicas mid-rolling-upgrade are distinguishable in
	// Prometheus. The build stamp cannot do that (there are no git tags, and a
	// SHA says nothing about schema compatibility).
	recordSchemaLedgerVersions(serveMetrics)

	// Readiness touches dependencies. An absent dependency reports "not
	// configured", never "healthy": a truthful absence is the point.
	serveHealth.RegisterDatabase(observability.ComponentSubmissionDB,
		securePreviewRuntime.submissionDB, "durable submission database is not configured")
	serveHealth.RegisterDatabase(observability.ComponentTerminologyDB,
		terminologyDB, "terminology database is not configured")
	serveHealth.RegisterPingable(observability.ComponentSessionStore,
		securePreviewRuntime.sessionStore, "Integration Session workspace is not configured")
	serveHealth.RegisterPingable(observability.ComponentProfileStore,
		profileStore, "profile store is not configured")
	serveHealth.RegisterPingable(observability.ComponentWorkflowStore,
		workflowLifecycleStore, "workflow lifecycle store is not configured")
	serveHealth.RegisterPingable(observability.ComponentEventStore,
		durableEventStore, "durable event store is not configured (in-memory)")
	serveHealth.RegisterPingable(observability.ComponentMappingStore,
		mappingStore, "terminology mapping store is not configured")

	// Pending autoroute expiry sweep. Reads already treat time-expired pending
	// rows as expired, so this only reconciles the stored status column; a
	// non-positive interval disables it.
	if mappingStore != nil {
		sweepInterval := runtimeConfig.Terminology.AutorouteSweepInterval
		if sweepInterval <= 0 {
			serveLog.Info("pending autoroute expiry sweep disabled",
				observability.F(observability.FieldComponent, "autoroute-sweep"),
				observability.F(observability.FieldEnabled, false))
		} else if sweeper, sweepErr := autoroute.NewSweeper(autoroute.SweeperConfig{
			Store:    mappingStore,
			Interval: sweepInterval,
			Observe:  autorouteSweepObserver(serveMetrics, serveLog),
		}); sweepErr != nil {
			serveLog.Warn("pending autoroute sweep disabled",
				observability.F(observability.FieldComponent, "autoroute-sweep"),
				observability.F(observability.FieldError, observability.Errf(sweepErr)))
		} else {
			autorouteSweeper = sweeper
		}
	}

	// Pending autoroute review notifications. Disabled unless a webhook URL is
	// configured, so the default deployment starts no component and makes no
	// network calls. Dispatch is asynchronous and bounded: a slow or failing
	// webhook can only drop notifications, never slow or fail resolution.
	if mappingStore != nil && runtimeConfig.Terminology.AutorouteNotify.Webhook != "" {
		notifyCfg := runtimeConfig.Terminology.AutorouteNotify
		if sink, sinkErr := autoroute.NewWebhookSink(notifyCfg.Webhook, notifyCfg.Timeout); sinkErr != nil {
			serveLog.Warn("pending autoroute review notifications disabled",
				observability.F(observability.FieldComponent, "autoroute-notify"),
				observability.F(observability.FieldError, observability.Errf(sinkErr)))
		} else if notifier, notifyErr := autoroute.NewReviewNotifier(autoroute.ReviewNotifierConfig{
			Store:                mappingStore,
			Sink:                 sink,
			Interval:             notifyCfg.Interval,
			MinConfidence:        notifyCfg.MinConfidence,
			Observe:              autorouteNotifyObserver(serveMetrics, serveLog),
			ObserveDelivery:      autorouteDeliveryObserver(serveMetrics, serveLog),
			DisableDurableClaims: observabilityMode.Legacy(),
		}); notifyErr != nil {
			serveLog.Warn("pending autoroute review notifications disabled",
				observability.F(observability.FieldComponent, "autoroute-notify"),
				observability.F(observability.FieldError, observability.Errf(notifyErr)))
		} else {
			autorouteNotifier = notifier
		}
	}

	// Slice 4.1e retention purge. Disabled unless the deployment supplies an
	// attributed retention policy document, so an unconfigured deployment purges
	// nothing. A malformed document fails startup rather than starting a
	// retention control that quietly never acts.
	if purger, policy, retentionErr := loadRetentionPurgerFromEnv(
		serveCtx, securePreviewRuntime.submissionDB, securePreviewRuntime.tenantID,
		retentionPurgeObserver(serveMetrics),
	); retentionErr != nil {
		return fmt.Errorf("configure retention purge: %w", retentionErr)
	} else if purger != nil {
		retentionPurger = purger
		serveLog.Info("retention purge enabled",
			observability.F(observability.FieldComponent, "retention-purge"),
			observability.F(observability.FieldDurationMs, purger.Interval().Milliseconds()),
			observability.F(observability.FieldVersion, policy.Version),
			observability.F(observability.FieldCount, purger.BatchSize()))
		if policy.PurgesNothing() {
			serveLog.Warn("retention policy retains every class indefinitely; nothing will be purged",
				observability.F(observability.FieldComponent, "retention-purge"),
				observability.F(observability.FieldOutcome, "no-op"))
		}
	} else {
		serveLog.Info("retention purge disabled",
			observability.F(observability.FieldComponent, "retention-purge"),
			observability.F(observability.FieldEnabled, false),
			observability.F(observability.FieldReason, "no retention policy configured"))
	}

	// Initialize LLM-powered features (optional - gracefully disabled if unavailable)
	llmCfg := llmConfigFromRuntime(runtimeConfig.LLM)
	llmStatus := "disabled"
	llmConfigured := false
	llmWarnings := []string{"LLM features disabled; set FI_FHIR_LLM_ENABLED=true to enable"}
	if runtimeConfig.LLM.Enabled {
		llmWarnings = []string{}
	}
	if !runtimeConfig.LLM.Enabled {
		serveLog.Info("LLM features disabled",
			observability.F(observability.FieldComponent, "llm"),
			observability.F(observability.FieldEnabled, false))
	} else if err := llmCfg.Validate(); err != nil {
		llmStatus = "unavailable"
		llmWarnings = append(llmWarnings, fmt.Sprintf("LLM configuration invalid: %v", err))
		serveLog.Warn("LLM features disabled",
			observability.F(observability.FieldComponent, "llm"),
			observability.F(observability.FieldReason, "configuration invalid"),
			observability.F(observability.FieldError, observability.Errf(err)))
	} else if llmClient, err := llm.New(llmCfg); err != nil {
		llmStatus = "unavailable"
		llmWarnings = append(llmWarnings, fmt.Sprintf("LLM client unavailable: %v", err))
		serveLog.Warn("LLM features disabled",
			observability.F(observability.FieldComponent, "llm"),
			observability.F(observability.FieldReason, "client unavailable"),
			observability.F(observability.FieldError, observability.Errf(err)))
	} else {
		llmStatus = "available"
		llmConfigured = true
		// Clinical entity extraction
		if extractor, err := extract.NewExtractor(extract.Config{
			Client:      llmClient,
			Model:       llmCfg.QualityModel,
			EnableCache: true,
		}); err != nil {
			llmStatus = "degraded"
			llmWarnings = append(llmWarnings, fmt.Sprintf("clinical extraction unavailable: %v", err))
			serveLog.Warn("clinical extraction disabled",
				observability.F(observability.FieldComponent, "llm-extraction"),
				observability.F(observability.FieldError, observability.Errf(err)))
		} else {
			resolverOpts = append(resolverOpts, resolvers.WithClinicalExtractor(extractor))
		}

		// Data quality analysis
		if analyzer, err := quality.NewAnalyzer(quality.AnalyzerConfig{
			Client: llmClient,
			Model:  llmCfg.QualityModel,
		}); err != nil {
			llmStatus = "degraded"
			llmWarnings = append(llmWarnings, fmt.Sprintf("quality analysis unavailable: %v", err))
			serveLog.Warn("quality analysis disabled",
				observability.F(observability.FieldComponent, "llm-quality"),
				observability.F(observability.FieldError, observability.Errf(err)))
		} else {
			resolverOpts = append(resolverOpts, resolvers.WithQualityAnalyzer(analyzer))
		}

		// Workflow copilot
		if workflowCopilot, err := copilot.NewWorkflowCopilot(copilot.CopilotConfig{
			Client: llmClient,
			Model:  llmCfg.QualityModel,
		}); err != nil {
			llmStatus = "degraded"
			llmWarnings = append(llmWarnings, fmt.Sprintf("workflow copilot unavailable: %v", err))
			serveLog.Warn("workflow copilot disabled",
				observability.F(observability.FieldComponent, "llm-copilot"),
				observability.F(observability.FieldError, observability.Errf(err)))
		} else {
			resolverOpts = append(resolverOpts, resolvers.WithWorkflowCopilot(workflowCopilot))
		}

		// Workflow explainer
		workflowExplainer := explain.NewWorkflowExplainer(llmClient, llmCfg.QualityModel)
		resolverOpts = append(resolverOpts, resolvers.WithWorkflowExplainer(workflowExplainer))

		// Warning explainer
		if warningExplainer, err := explain.NewWarningExplainer(explain.ExplainerConfig{
			Client:      llmClient,
			Model:       llmCfg.QualityModel,
			EnableCache: true,
		}); err != nil {
			llmStatus = "degraded"
			llmWarnings = append(llmWarnings, fmt.Sprintf("warning explainer unavailable: %v", err))
			serveLog.Warn("warning explainer disabled",
				observability.F(observability.FieldComponent, "llm-explainer"),
				observability.F(observability.FieldError, observability.Errf(err)))
		} else {
			resolverOpts = append(resolverOpts, resolvers.WithWarningExplainer(warningExplainer))
		}

		serveLog.Info("LLM features enabled: extraction, quality, copilot, explainers",
			observability.F(observability.FieldComponent, "llm"),
			observability.F(observability.FieldEnabled, true))

		// Terminology autoroute engine (requires LLM + semantic search)
		if mappingStore != nil {
			semanticCfg := semantic.DefaultSearchConfig().WithEnv()
			if searcher, err := semantic.NewSearcher(semanticCfg); err != nil {
				llmStatus = "degraded"
				llmWarnings = append(llmWarnings, fmt.Sprintf("autoroute unavailable: semantic search init failed: %v", err))
				serveLog.Warn("terminology autoroute disabled",
					observability.F(observability.FieldComponent, "autoroute-engine"),
					observability.F(observability.FieldReason, "semantic search initialisation failed"),
					observability.F(observability.FieldError, observability.Errf(err)))
			} else {
				// Create autoroute engine with semantic search + LLM ranking
				autorouteEngine = autoroute.NewEngine(searcher, llmClient, autoroute.DefaultConfig())
				resolverOpts = append(resolverOpts, resolvers.WithAutorouteEngine(autorouteEngine))
				serveLog.Info("terminology autoroute engine enabled",
					observability.F(observability.FieldComponent, "autoroute-engine"),
					observability.F(observability.FieldEnabled, true))
			}
		}
	}
	resolverOpts = append(resolverOpts, resolvers.WithLLMCapability(resolvers.NewLLMCapability(
		runtimeConfig.LLM.Enabled,
		llmCfg,
		llmStatus,
		llmWarnings,
	)))

	// Initialize Temporal worker for terminology workflows (requires autoroute engine + mapping store)
	if temporalAddr != "" && autorouteEngine != nil && mappingStore != nil {
		workerCfg := termworkflow.WorkerConfig{
			HostPort:  temporalAddr,
			Namespace: temporalNamespace,
		}
		worker, workerErr := termworkflow.NewWorker(context.Background(), workerCfg, autorouteEngine, mappingStore)
		if workerErr != nil {
			serveLog.Warn("temporal worker disabled",
				observability.F(observability.FieldComponent, "temporal-worker"),
				observability.F(observability.FieldError, observability.Errf(workerErr)))
		} else {
			errCh := worker.StartAsync()
			go func() {
				if err := <-errCh; err != nil {
					serveLog.Error("temporal worker stopped",
						observability.F(observability.FieldComponent, "temporal-worker"),
						observability.F(observability.FieldError, observability.Errf(err)))
				}
			}()
			temporalWorker = worker
			resolverOpts = append(resolverOpts, resolvers.WithTemporalWorker(worker))
			serveLog.Info("temporal terminology review worker started",
				observability.F(observability.FieldComponent, "temporal-worker"),
				observability.F(observability.FieldEnabled, true))
		}
	}

	// Initialize Temporal client for GraphQL operations (separate from worker client)
	if temporalAddr != "" {
		var err error
		temporalClient, err = client.Dial(client.Options{
			HostPort:  temporalAddr,
			Namespace: temporalNamespace,
		})
		if err != nil {
			serveLog.Warn("temporal client disabled",
				observability.F(observability.FieldComponent, "temporal-client"),
				observability.F(observability.FieldError, observability.Errf(err)))
		} else {
			resolverOpts = append(resolverOpts, resolvers.WithTemporalClient(temporalClient))
			serveLog.Info("temporal client connected",
				observability.F(observability.FieldComponent, "temporal-client"),
				observability.F(observability.FieldAddress, temporalAddr))
		}
	}

	// The GraphQL `health` query projects the same component set the probes
	// serve, instead of the hardcoded "healthy" it returned before this slice.
	// In legacy mode the resolver falls back to its own wiring, which is what
	// the negative control asserts on.
	if !observabilityMode.Legacy() {
		resolverOpts = append(resolverOpts, resolvers.WithHealthReporter(serveHealth))
	}

	// .loom/38 C-0: every adapter, the LLM client, and the retention purge are
	// decided by now, so this is the one point that can describe what this
	// replica composed. The resolver and the connection catalog share the
	// same description; neither reads the environment itself.
	engineRuntime, err := buildEngineRuntimeDescription(securePreviewRuntime, engineRuntimeFacts{
		version:             version,
		host:                host,
		port:                port,
		controlPlane:        operatorControlPlaneConfigured,
		integrationSessions: securePreviewRuntime.sessionStore != nil,
		streaming:           securePreviewRuntime.sessionStore != nil,
		retentionPurge:      retentionPurger != nil,
		llmConfigured:       llmConfigured,
	})
	if err != nil {
		return fmt.Errorf("describe engine runtime: %w", err)
	}
	resolverOpts = append(resolverOpts, resolvers.WithEngineRuntime(engineRuntime))
	connectionCatalogConfigured := false
	definitionAuthoringConfigured := false
	if connectionStore != nil {
		var definitions connection.DefinitionCatalog
		if lifecycleCatalog != nil {
			definitions = lifecycleCatalog
		}
		connectionService, err := connection.NewService(connectionStore, definitions, engineRuntime, securePreviewRuntime.tenantID)
		if err != nil {
			return fmt.Errorf("configure connection catalog: %w", err)
		}
		// The staleness of every replica's observation rows is judged against
		// the cadence the replicas report at (runtimeObservationReporter).
		connectionService.SetObservationInterval(runtimeReportInterval)
		resolverOpts = append(resolverOpts, resolvers.WithConnectionCatalog(connectionService))
		connectionCatalogConfigured = true
		if lifecycleCatalog != nil {
			if err := definitionAuthoring.bind(connectionService, engineRuntime); err != nil {
				return err
			}
			registryProof, err := authoring.NewRegistry(securePreviewRuntime.tenantID, securePreviewRuntime.composition.registry)
			if err != nil {
				return fmt.Errorf("configure definition authoring registry: %w", err)
			}
			authoringService, err := authoring.NewService(authoring.Config{
				Catalog: lifecycleCatalog, Revisions: connectionService, Registry: registryProof,
				TenantID: securePreviewRuntime.tenantID, ValidationMaxAgeSeconds: definitionAuthoring.maxAge,
				RealSource: definitionAuthoring.realSource,
			})
			if err != nil {
				return fmt.Errorf("configure definition authoring: %w", err)
			}
			resolverOpts = append(resolverOpts, resolvers.WithDefinitionAuthoring(authoringService))
			definitionAuthoringConfigured = true
			serveLog.Info("definition authoring configured",
				observability.F(observability.FieldComponent, "definition-authoring"),
				observability.F(observability.FieldEnabled, definitionAuthoring.realSource != nil))
		}
		serveLog.Info("connection catalog configured",
			observability.F(observability.FieldComponent, "connection-catalog"),
			observability.F(observability.FieldDriver, "postgres"))
		// .loom/38 C-2: sample intake rides this service, and the capture
		// taps wrapped around admission become active here.
		intakeEnabled, err := securePreviewRuntime.connectionIntake.bind(serveCtx, connectionIntakeBinding{
			tenantID: securePreviewRuntime.tenantID, service: connectionService, store: connectionStore,
			sessions: securePreviewRuntime.sessionStore, metrics: serveMetrics, logger: serveLog,
		})
		if err != nil {
			return err
		}
		serveLog.Info("connection sample intake",
			observability.F(observability.FieldComponent, "connection-capture"),
			observability.F(observability.FieldEnabled, intakeEnabled))
	}

	// Create resolver
	resolver := resolvers.NewResolver(resolverOpts...)

	// Durable Integration Session fanout. Without it a subscription pinned to
	// replica A never sees a run executed on replica B.
	sessionHub := resolver.IntegrationSessionHub()
	sessionHub.SetObserver(sessionStreamObserver(serveMetrics, serveLog))
	sessionRelay, err := newSessionStreamRelay(
		securePreviewRuntime.sessionStore, sessionHub, serveMetrics, observabilityMode, serveLog,
	)
	if err != nil {
		return fmt.Errorf("configure Integration Session stream relay: %w", err)
	}
	if sessionRelay != nil {
		serveLog.Info("integration session durable stream fanout enabled",
			observability.F(observability.FieldComponent, "session-stream-relay"),
			observability.F(observability.FieldDurationMs, sessionRelay.Interval().Milliseconds()))
	}

	// Bind the observation seams the four previously blind components now have.
	bindMLLPObservation(securePreviewRuntime.mllpServer.Service(), serveMetrics, serveLog)
	bindMLLPRateQuotaObservation(securePreviewRuntime.mllpRateQuota, serveMetrics)
	bindDeliveryObservation(securePreviewRuntime.deliveryWorker, serveMetrics, serveLog, serveTracing)
	bindBatchObservation(securePreviewRuntime.batchRunner, serveMetrics, serveLog)

	// The metrics listener is the second port every checked-in deployment
	// artifact already advertises. Binding happens here so a port conflict is a
	// startup error rather than a silently failing scrape.
	var metricsServer *observability.MetricsServer
	if observabilityConfig.MetricsEnabled && !observabilityMode.Legacy() {
		metricsServer, err = observability.NewMetricsServer(observability.MetricsServerConfig{
			Host:        host,
			Port:        observabilityConfig.MetricsPort,
			Path:        observabilityConfig.MetricsEndpoint,
			Handler:     serveMetrics.Handler(),
			ReadTimeout: timeout,
		})
		if err != nil {
			return fmt.Errorf("configure metrics listener: %w", err)
		}
		defer func() { _ = metricsServer.Close() }()
		serveLog.Info("prometheus metrics listener bound",
			observability.F(observability.FieldComponent, "metrics"),
			observability.F(observability.FieldAddress, metricsServer.Addr()),
			observability.F(observability.FieldPath, metricsServer.Path()))
	} else {
		serveLog.Info("prometheus metrics disabled",
			observability.F(observability.FieldComponent, "metrics"),
			observability.F(observability.FieldEnabled, false))
	}

	// Runtime health onto the deployed lifecycle snapshot. Before this slice
	// integration_lifecycle_snapshots.health was written at deploy time and
	// never again, because ReportHealth had no non-test caller.
	var runtimeHealthReporter *lifecycleHealthReporter
	if !observabilityMode.Legacy() {
		runtimeHealthReporter = newLifecycleHealthReporter(
			lifecycleCatalog,
			securePreviewRuntime.tenantID,
			serveDurableDefinitionIDs(securePreviewRuntime),
			"fi-fhir-runtime",
			serveHealth,
			runtimeReportInterval,
			serveLog,
		)
	}
	// .loom/39 step 1: which documents this replica mounted, per replica, on
	// the same cadence. Only a replica with the connection ledger can say.
	var runtimeObservations *runtimeObservationReporter
	if connectionStore != nil && engineRuntime.ReplicaID != engineRuntimeReplicaUnavailable {
		runtimeObservations = newRuntimeObservationReporter(connectionStore, engineRuntime, runtimeReportInterval, serveLog)
	}
	if runtimeObservations == nil {
		serveLog.Info("runtime observation heartbeat disabled: no connection ledger or replica id",
			observability.F(observability.FieldComponent, "runtime-observations"),
			observability.F(observability.FieldEnabled, false))
	}

	// Create server config
	serverConfig := &graphql.ServerConfig{
		Host:                           host,
		Port:                           port,
		Path:                           path,
		PlaygroundEnabled:              playground,
		PlaygroundPath:                 playgroundPath,
		WebSocketPath:                  path + "/ws",
		MaxDepth:                       maxDepth,
		MaxComplexity:                  maxComplexity,
		Timeout:                        timeout,
		Introspection:                  introspection,
		AllowedOrigins:                 securePreviewRuntime.allowedOrigins,
		MaxRequestBodyBytes:            graphqlRequestBodyLimit,
		IntegrationSessionStreaming:    securePreviewRuntime.sessionStore != nil,
		IntegrationSessionsConfigured:  securePreviewRuntime.sessionStore != nil,
		LLMConfigured:                  llmConfigured,
		OperatorControlPlaneConfigured: operatorControlPlaneConfigured,
		ConnectionCatalogConfigured:    connectionCatalogConfigured,
		DefinitionAuthoringConfigured:  definitionAuthoringConfigured,
		Authenticator:                  securePreviewRuntime.authenticator,
		TrustedNetworkAuthenticator:    securePreviewRuntime.trustedNetwork,
		CloudflareAccessAuthenticator:  securePreviewRuntime.accessIdentity,
		HL7IngressPath:                 securePreviewRuntime.ingressPath,
		HL7IngressHandler:              serveMetrics.IngressMiddleware(securePreviewRuntime.ingressHandler),
		SoftwareVersion:                version,
		Logger:                         serveLog,
	}
	if !observabilityMode.Legacy() {
		serverConfig.Health = serveHealth
	}

	// Create and start server
	server, err := graphql.NewServer(resolver, serverConfig)
	if err != nil {
		return fmt.Errorf("configure GraphQL server: %w", err)
	}
	// Sprint 4 Lane S4-E: the transport gate enumerates every root field. The
	// compatibility grant is still compiled in and still expands to the whole
	// surface, so print it the way the delivery worker prints its identity mode
	// — an operator should be able to see from the startup log that the
	// deployment is relying on a deprecated blanket role.
	serveLog.Info(graphql.TransportGatePolicyLine(),
		observability.F(observability.FieldComponent, "transport-gate"))

	// Set up signal handling for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	// Start all configured ingress servers under one cancellation boundary.
	type componentError struct {
		name string
		err  error
	}
	// Background component table.
	//
	// Lane ownership note (`.loom/31-sprint3-execution-specs.md`): Slice 4.3 owns
	// this table's shape. Sibling lanes append their own component *after* their
	// own subsystem's block and add a matching entry to markComponent and
	// waitForBackgroundStops rather than restructuring the table.
	// Capacity 12 against eleven senders. It was 10 against nine, one slot of
	// headroom, and waitForBackgroundStops returns early on the first non-nil
	// error — so an overflow is a silent shutdown hang, not a compile error and
	// not something any test covers. Slice 4.4e adds the eleventh sender and
	// takes the repair with it (`.loom/33` correction 59); a lane adding the
	// twelfth raises this again.
	errCh := make(chan componentError, 12)

	// markComponent keeps readiness, metrics, and the shutdown table reading from
	// one source of truth, so `/ready` cannot claim a listener the process never
	// started.
	markComponent := func(name string, state observability.ComponentState) {
		serveHealth.SetComponentState(name, state)
		serveMetrics.SetComponentState(name, state)
	}
	markComponent(observability.ComponentGraphQL, observability.ComponentRunning)
	for _, name := range []string{
		observability.ComponentMetrics, observability.ComponentMLLP, observability.ComponentDelivery,
		observability.ComponentBatch, observability.ComponentAutorouteSweep,
		observability.ComponentAutorouteNotify, observability.ComponentSessionStream,
		observability.ComponentRetentionPurge, observability.ComponentMLLPRateQuota,
	} {
		markComponent(name, observability.ComponentNotConfigured)
	}

	go func() {
		errCh <- componentError{name: "GraphQL", err: server.Start()}
	}()
	if metricsServer != nil {
		markComponent(observability.ComponentMetrics, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "metrics", err: metricsServer.Run(serveCtx)}
		}()
	}
	if sessionRelay != nil {
		markComponent(observability.ComponentSessionStream, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "session-stream", err: sessionRelay.Run(serveCtx)}
		}()
	}
	if runtimeObservations != nil {
		// Like the health report, never in the component table: a failed
		// heartbeat must not stop the process.
		go func() { _ = runtimeObservations.Run(serveCtx) }()
		serveLog.Info("runtime observation heartbeat enabled",
			observability.F(observability.FieldComponent, "runtime-observations"),
			observability.F(observability.FieldWorkerID, engineRuntime.ReplicaID),
			observability.F(observability.FieldEnabled, true))
	}
	if runtimeHealthReporter != nil {
		// Deliberately not in the component table: a health *report* failing must
		// never stop the process, and Run only returns on cancellation.
		go func() { _ = runtimeHealthReporter.Run(serveCtx) }()
		serveLog.Info("lifecycle runtime health reporting enabled",
			observability.F(observability.FieldComponent, "lifecycle-health"),
			observability.F(observability.FieldEnabled, true))
	}
	observability.StartReadinessRefresh(serveCtx, serveHealth, serveMetrics, 15*time.Second)
	if securePreviewRuntime.mllpServer != nil {
		markComponent(observability.ComponentMLLP, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "MLLP", err: securePreviewRuntime.mllpServer.ListenAndServe(serveCtx)}
		}()
		serveLog.Info("MLLP listener enabled from immutable source revision",
			observability.F(observability.FieldComponent, "mllp"),
			observability.F(observability.FieldEnabled, true))
	}
	if securePreviewRuntime.mllpRateQuota != nil {
		markComponent(observability.ComponentMLLPRateQuota, observability.ComponentRunning)
		go func() {
			errCh <- componentError{
				name: "mllp-rate-quota",
				err:  securePreviewRuntime.mllpRateQuota.Run(serveCtx),
			}
		}()
		fmt.Printf(
			"MLLP rate quota enabled: deployment-wide, claimed every %s on a %s lease\n",
			mllp.DefaultClaimInterval, mllp.DefaultLeaseTTL,
		)
	}
	if securePreviewRuntime.deliveryWorker != nil {
		markComponent(observability.ComponentDelivery, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "delivery", err: securePreviewRuntime.deliveryWorker.Run(serveCtx)}
		}()
		serveLog.Info("durable delivery worker enabled",
			observability.F(observability.FieldComponent, "delivery-worker"),
			observability.F(observability.FieldEnabled, true))
		if securePreviewRuntime.deliveryIdentity == "" {
			serveLog.Warn("destination identity not configured; no integration.deliver decision on the dispatch path",
				observability.F(observability.FieldComponent, "destination-identity"),
				observability.F(observability.FieldEnabled, false))
		} else {
			serveLog.Info("destination identity configured",
				observability.F(observability.FieldComponent, "destination-identity"),
				observability.F(observability.FieldMode, securePreviewRuntime.deliveryIdentity))
		}
	}
	if securePreviewRuntime.batchRunner != nil {
		markComponent(observability.ComponentBatch, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "batch", err: securePreviewRuntime.batchRunner.Run(serveCtx)}
		}()
		serveLog.Info("lifecycle-gated batch ingestion enabled",
			observability.F(observability.FieldComponent, "batch-runner"),
			observability.F(observability.FieldEnabled, true))
	}
	if autorouteSweeper != nil {
		markComponent(observability.ComponentAutorouteSweep, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "autoroute-sweep", err: autorouteSweeper.Run(serveCtx)}
		}()
		serveLog.Info("pending autoroute expiry sweep enabled",
			observability.F(observability.FieldComponent, "autoroute-sweep"),
			observability.F(observability.FieldDurationMs, autorouteSweeper.Interval().Milliseconds()))
	}
	if autorouteNotifier != nil {
		markComponent(observability.ComponentAutorouteNotify, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "autoroute-notify", err: autorouteNotifier.Run(serveCtx)}
		}()
		serveLog.Info("pending autoroute review notifications enabled",
			observability.F(observability.FieldComponent, "autoroute-notify"),
			observability.F(observability.FieldDurationMs, autorouteNotifier.Interval().Milliseconds()),
			observability.F(observability.FieldStatus, fmt.Sprintf("min_confidence=%.2f", autorouteNotifier.MinConfidence())))
	}
	if retentionPurger != nil {
		markComponent(observability.ComponentRetentionPurge, observability.ComponentRunning)
		go func() {
			errCh <- componentError{name: "retention-purge", err: retentionPurger.Run(serveCtx)}
		}()
	}
	cleanupExternalRuntimes := func() {
		if temporalWorker != nil {
			temporalWorker.Stop()
		}
		if temporalClient != nil {
			temporalClient.Close()
		}
	}
	waitForBackgroundStops := func(alreadyStopped string) error {
		waiting := map[string]bool{
			"metrics":          metricsServer != nil && alreadyStopped != "metrics",
			"MLLP":             securePreviewRuntime.mllpServer != nil && alreadyStopped != "MLLP",
			"delivery":         securePreviewRuntime.deliveryWorker != nil && alreadyStopped != "delivery",
			"batch":            securePreviewRuntime.batchRunner != nil && alreadyStopped != "batch",
			"session-stream":   sessionRelay != nil && alreadyStopped != "session-stream",
			"autoroute-sweep":  autorouteSweeper != nil && alreadyStopped != "autoroute-sweep",
			"autoroute-notify": autorouteNotifier != nil && alreadyStopped != "autoroute-notify",
			"retention-purge":  retentionPurger != nil && alreadyStopped != "retention-purge",
			"mllp-rate-quota": securePreviewRuntime.mllpRateQuota != nil &&
				alreadyStopped != "mllp-rate-quota",
		}
		// A component that stopped is no longer ready, whatever else happens
		// during shutdown.
		componentMetricNames := map[string]string{
			"metrics":          observability.ComponentMetrics,
			"MLLP":             observability.ComponentMLLP,
			"delivery":         observability.ComponentDelivery,
			"batch":            observability.ComponentBatch,
			"session-stream":   observability.ComponentSessionStream,
			"autoroute-sweep":  observability.ComponentAutorouteSweep,
			"autoroute-notify": observability.ComponentAutorouteNotify,
			"retention-purge":  observability.ComponentRetentionPurge,
			"mllp-rate-quota":  observability.ComponentMLLPRateQuota,
		}
		if name, ok := componentMetricNames[alreadyStopped]; ok {
			markComponent(name, observability.ComponentStopped)
		}
		remaining := 0
		for _, enabled := range waiting {
			if enabled {
				remaining++
			}
		}
		if remaining == 0 {
			return nil
		}
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		for remaining > 0 {
			select {
			case component := <-errCh:
				if !waiting[component.name] {
					continue
				}
				waiting[component.name] = false
				if name, ok := componentMetricNames[component.name]; ok {
					markComponent(name, observability.ComponentStopped)
				}
				remaining--
				if component.err != nil {
					return fmt.Errorf("%s component shutdown: %w", component.name, component.err)
				}
			case <-timer.C:
				return fmt.Errorf("integration component shutdown timed out")
			}
		}
		return nil
	}

	// Wait for signal or error
	select {
	case sig := <-sigCh:
		serveLog.Info("shutdown signal received",
			observability.F(observability.FieldComponent, "serve"),
			observability.F(observability.FieldSignal, sig.String()))
		cancelServe()

		// Stop Temporal worker first (allows in-flight workflows to complete)
		if temporalWorker != nil {
			serveLog.Info("stopping temporal worker",
				observability.F(observability.FieldComponent, "temporal-worker"))
		}
		cleanupExternalRuntimes()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			return err
		}
		return waitForBackgroundStops("")
	case component := <-errCh:
		cancelServe()
		cleanupExternalRuntimes()
		if component.name != "GraphQL" {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdownCtx)
		}
		if err := waitForBackgroundStops(component.name); err != nil {
			return err
		}
		if component.err != nil && !errors.Is(component.err, http.ErrServerClosed) {
			return fmt.Errorf("%s component stopped: %w", component.name, component.err)
		}
		return nil
	}
}

func llmConfigFromRuntime(runtime config.LLMConfig) llm.Config {
	cfg := llm.DefaultConfig()
	cfg.BaseURL = runtime.BaseURL
	cfg.APIKey = runtime.APIKey
	cfg.DefaultModel = runtime.DefaultModel
	cfg.QualityModel = runtime.QualityModel
	cfg.Timeout = runtime.Timeout
	cfg.MaxRetries = runtime.MaxRetries
	return cfg
}

// serveUsage is `serve --help`. The engine runtime's property allowlist is pinned to
// exactly the environment keys it documents (TestServePropertiesAreExactlyTheDocumentedKeys).
const serveUsage = `fi-fhir serve - Start GraphQL API server

Start a GraphQL API server for healthcare event management. The server provides:
- An authenticated, side-effect-free integration preview mutation
- An optional deployed-release MLLP listener with durable ACK semantics
- An optional deployed-release S3/SFTP batch ingestion worker
- An optional PostgreSQL-backed Kafka delivery worker
- A health query for validating preview credentials
- Interactive GraphQL Playground (optional)

The server fails closed unless the authenticated preview runtime is configured.
Static mode preserves the local/preview compatibility bearer; OIDC mode verifies
each caller through issuer discovery and JWKS. The integration:preview role can
call only health and previewIntegrationMessage; legacy GraphQL operations require
the separate graphql:operator role.

Usage:
  fi-fhir serve [options]

Options:
  -H, --host <addr>         Host address to bind (default: 0.0.0.0)
  -p, --port <port>         Port to listen on (default: 8081)
      --path <path>         GraphQL endpoint path (default: /graphql)
      --playground-path <p> Playground path (default: /)
      --no-playground       Disable GraphQL Playground
      --no-introspection    Disable GraphQL introspection
  -w, --workflow <file>     Workflow DSL file for event processing
      --temporal <addr>     Temporal server address (e.g., localhost:7233)
                            Also reads from TEMPORAL_ADDRESS env var
      --temporal-namespace  Temporal namespace (default: terminology-mapping)
                            Also reads from TEMPORAL_NAMESPACE env var
      --max-depth <n>       Maximum query depth (default: 10)
      --max-complexity <n>  Maximum query complexity (default: 1000)
      --timeout <duration>  Request timeout (default: 30s)
      --dry-run             Print effective server config and exit
  -h, --help                Show this help message

Endpoints:
  GET  /          - GraphQL Playground (if enabled)
  POST /graphql   - Authenticated JSON GraphQL endpoint (POST only)
  POST /v1/hl7v2  - Authenticated durable HL7v2 ingress (when enabled)
  GET  /graphql/ws - Not mounted during the authenticated preview phase
  GET  /health    - Health check endpoint

Required environment:
  FI_FHIR_DEPLOYMENT_TENANT_ID       Deployment tenant bound to the registry
  FI_FHIR_GRAPHQL_AUTH_MODE          static (default) or oidc
  FI_FHIR_GRAPHQL_ALLOWED_ORIGINS    Comma-separated exact http(s) origins
  FI_FHIR_INTEGRATION_REGISTRY_PATH  Immutable preview registry JSON path

Static authentication environment:
  FI_FHIR_GRAPHQL_PRINCIPAL_ID       Server-owned compatibility principal
  FI_FHIR_GRAPHQL_ROLES              Must include integration:preview
  FI_FHIR_GRAPHQL_BEARER_TOKEN       Bearer secret (24+ canonical bytes), or
  FI_FHIR_GRAPHQL_BEARER_TOKEN_FILE  path to the bearer secret; set exactly one

Optional static-mode service authentication:
  FI_FHIR_GRAPHQL_SERVICE_BEARER_TOKEN_FILE  Separate service bearer secret file
  FI_FHIR_GRAPHQL_SERVICE_PRINCIPAL_ID       Distinct service principal; set both
    Fixed roles: integration.operator and integration:preview. This credential
    does not inherit the IDE or trusted-network roles. An explicit bearer is
    checked before trusted-network or Cloudflare Access identity.

OIDC authentication environment:
  FI_FHIR_GRAPHQL_OIDC_ISSUER_URL    HTTPS issuer discovery URL
  FI_FHIR_GRAPHQL_OIDC_AUDIENCE      Required token audience
  FI_FHIR_GRAPHQL_OIDC_TENANT_CLAIM  Tenant claim name (default: tenant_id)
  FI_FHIR_GRAPHQL_OIDC_ROLES_CLAIM   Roles claim name (default: roles)
  FI_FHIR_GRAPHQL_OIDC_SIGNING_ALGS  Allowlist (default: RS256)
  OIDC bearer tokens must carry a protected typ=at+jwt header. Discovery and
  JWKS requests remain HTTPS-only and bounded; redirects are rejected.

Optional static-mode trusted-network access:
  FI_FHIR_GRAPHQL_TRUSTED_CIDRS      Comma-separated LAN CIDRs allowed without
                                     a bearer token; never include pod/service CIDRs
  FI_FHIR_GRAPHQL_TRUSTED_CIDRS_ALLOW_ANY  true admits a prefix of length 0
    (0.0.0.0/0, ::/0), which gives FI_FHIR_GRAPHQL_ROLES to every caller; refused
    at startup without it. For a public least-privilege deployment only (the
    hosted demo: integration:preview, no database); serve logs a WARN naming the roles.

Optional FHIR client environment:
  FI_FHIR_FHIR_SERVER_URL (deprecated alias of FI_FHIR_FHIR_BASE_URL)

Optional workflow and FHIR subscription allowlists (unset = most restrictive):
  FI_FHIR_WORKFLOW_EXEC_ALLOWLIST      Absolute executables the exec action may run;
    empty refuses every command. Workflow YAML allowlists can only narrow it.
  FI_FHIR_WORKFLOW_DEBUG_ACTIONS       Action types the debugger executes for real;
    empty stubs every action as a recorded no-op. exec is never allowed.
  FI_FHIR_WORKFLOW_DEBUG_MAX_SESSIONS  Debug sessions per process (default: 8; 0 disables)
  FI_FHIR_WORKFLOW_DEBUG_SESSION_TTL   Debug session lifetime (default: 15m)
  FI_FHIR_FHIR_SUBSCRIPTION_ALLOWED_HOSTS  Comma-separated exact hosts or *.suffix
    that FHIR subscription management may contact over https; empty refuses all.
  FI_FHIR_FHIR_SUBSCRIPTION_MAX_CLIENTS    Cached subscription clients (default: 32)

Optional operator control-plane environment:
  FI_FHIR_OPERATOR_CONTROL_PLANE_ENABLED  true initializes PostgreSQL-backed
    operator services independently of ingestion, delivery, or sessions (default: false).
    Available only with serve; applies submission, lifecycle, and destination migrations.
    Operator reads still require integration.operator; mutations require additional roles.
  FI_FHIR_LIFECYCLE_VALIDATION_MAX_AGE  Seconds a definition's connection validation stays
    current when the Studio's definition editor authors it with the default deployment
    policy (default: 300; 5-86400). REAL validation runs only for the batch source this
    replica mounts; STATIC and SKIP are recorded with their own codes.

Optional integration session environment:
  FI_FHIR_INTEGRATION_SESSION_ENABLED  true enables the PostgreSQL-backed session
    workspace and connection sample intake (default: false). Available only with serve.
  FI_FHIR_INTEGRATION_SESSION_RETENTION_KEY_FILE
                                       Optional 32-byte AES-GCM key for retained payloads
  FI_FHIR_CONNECTION_SECRET_*          Env secrets a connection peek may resolve;
    any other env key a draft binds is refused. Files come from connections/ under
    FI_FHIR_DELIVERY_IDENTITY_SECRET_DIR.
  FI_FHIR_DATABASE_*                   Shared PostgreSQL session store

Optional durable HL7v2 ingress environment:
  FI_FHIR_HTTP_INGRESS_AUTH_MODE       bearer, hmac-sha256, or oauth2; unset disables
  FI_FHIR_HTTP_INGRESS_PRINCIPAL_ID    Bound service principal (bearer/HMAC)
  FI_FHIR_HTTP_INGRESS_INTEGRATION_ID  Bound server-owned integration
  FI_FHIR_HTTP_INGRESS_SECRET          Bearer/HMAC credential (direct local use), or
  FI_FHIR_HTTP_INGRESS_SECRET_FILE     credential file; set exactly one
  FI_FHIR_HTTP_INGRESS_OAUTH_ISSUER_URL          OAuth2 issuer discovery URL
  FI_FHIR_HTTP_INGRESS_OAUTH_AUDIENCE            Required access-token audience
  FI_FHIR_HTTP_INGRESS_OAUTH_TENANT_CLAIM        Tenant claim (default tenant_id)
  FI_FHIR_HTTP_INGRESS_OAUTH_ROLES_CLAIM         Roles claim (default roles)
  FI_FHIR_HTTP_INGRESS_OAUTH_CLIENT_ID_CLAIM     Client ID claim (default client_id)
  FI_FHIR_HTTP_INGRESS_OAUTH_SIGNING_ALGS        Allowed algorithms (default RS256)
  FI_FHIR_HTTP_INGRESS_OAUTH_ALLOWED_CLIENT_IDS  Comma-separated allowed OAuth2 clients
  FI_FHIR_HTTP_INGRESS_MAX_BODY_BYTES  Positive value no greater than 1048576
  FI_FHIR_DATABASE_*                   PostgreSQL settings; no memory fallback

Optional deployed MLLP environment:
  FI_FHIR_MLLP_SOURCE_CONFIG_PATH      Immutable content-addressed source JSON
  FI_FHIR_MLLP_DEFINITION_ID           Lifecycle definition selected by server config
  FI_FHIR_MLLP_PRINCIPAL_ID            Compatibility-mode MLLP service principal
  FI_FHIR_MLLP_REQUIRE_CLIENT_IDENTITY Refuse to start without clients.identities
  FI_FHIR_MLLP_TLS_CERT_FILE           Server certificate PEM (mutual TLS mode)
  FI_FHIR_MLLP_TLS_KEY_FILE            Server private key PEM (mutual TLS mode)
  FI_FHIR_MLLP_TLS_CLIENT_CA_FILE      Trusted client CA PEM (mutual TLS mode)
  FI_FHIR_DATABASE_*                   Shared PostgreSQL lifecycle/submission store

Optional deployed S3/SFTP batch environment:
  FI_FHIR_BATCH_SOURCE_CONFIG_PATH     Immutable content-addressed source JSON
  FI_FHIR_BATCH_DEFINITION_ID          Lifecycle definition selected by server config
  FI_FHIR_BATCH_PRINCIPAL_ID           Compatibility-mode batch service principal
  FI_FHIR_BATCH_REQUIRE_WORKLOAD_IDENTITY
                                       Refuse to start without a workload block
  FI_FHIR_BATCH_WORKER_ID              Canonical PostgreSQL lease owner
  FI_FHIR_BATCH_S3_ACCESS_KEY[_FILE]   S3 access key source
  FI_FHIR_BATCH_S3_SECRET_KEY[_FILE]   S3 secret key source
  FI_FHIR_BATCH_SFTP_KNOWN_HOSTS_FILE  Required pinned SSH host keys
  FI_FHIR_BATCH_SFTP_PASSWORD[_FILE]   Password auth source, or
  FI_FHIR_BATCH_SFTP_PRIVATE_KEY_FILE  Private-key auth source
  FI_FHIR_BATCH_SFTP_PRIVATE_KEY_PASSPHRASE[_FILE]
                                       Passphrase source for an encrypted private key
  FI_FHIR_DATABASE_*                   Shared lifecycle/submission/checkpoint store

Optional telemetry environment:
  FI_FHIR_TELEMETRY_CORRELATION_KEY[_FILE]
                                       Hex or base64 of 32+ random bytes keying the
                                       HMAC digest of X-Correlation-ID on spans and
                                       logs; unset keeps an unkeyed sha256 digest and WARNs
  FI_FHIR_TRACING_ENABLED              true enables OTLP/HTTP tracing; unset or false (default)
    leaves tracing off and the two settings below unused
  FI_FHIR_TRACING_ENDPOINT             OTLP HTTP(S) collector URL; required when enabled
  FI_FHIR_TRACING_SAMPLER              Trace sampling ratio, 0.0-1.0 (default 0.1)

Optional durable Kafka delivery environment:
  FI_FHIR_DELIVERY_WORKER_ENABLED      true enables the worker; unset disables
  FI_FHIR_DELIVERY_WORKER_ID           Canonical lease owner (hostname-pid default)
  FI_FHIR_QUEUE_DRIVER                 Must be kafka
  FI_FHIR_QUEUE_BROKERS                Comma-separated broker addresses
  FI_FHIR_QUEUE_CLIENT_ID              Kafka client identifier
  FI_FHIR_QUEUE_TLS                    true enables TLS 1.3+
  FI_FHIR_QUEUE_TLS_ROOT_CA_FILE       Optional trusted root CA PEM
  FI_FHIR_QUEUE_USERNAME               Optional SASL/PLAIN username (TLS required)
  FI_FHIR_QUEUE_PASSWORD               Password, or use the file setting below
  FI_FHIR_QUEUE_PASSWORD_FILE          Single-line password file
  FI_FHIR_DELIVERY_MAX_ATTEMPTS        Bounded attempts including first publish
  FI_FHIR_DELIVERY_RETRY_BASE_DELAY    Initial retry delay
  FI_FHIR_DELIVERY_RETRY_MAX_DELAY     Maximum retry delay
  FI_FHIR_DELIVERY_LEASE_DURATION      Outbox lease held per claim, Go duration (default 30s)
  FI_FHIR_DELIVERY_POLL_INTERVAL       Idle wait between outbox claims, Go duration (default 250ms)
  FI_FHIR_DELIVERY_PUBLISH_TIMEOUT     One publish attempt bound, below the lease (default 10s)
  FI_FHIR_DELIVERY_IDENTITY_MODE       strict or compatibility; unset disables the
    destination identity decision, and any other identity setting is then refused
  FI_FHIR_DELIVERY_IDENTITY_REGISTRY_PATH
                                       Destination registry JSON (required with a mode)
  FI_FHIR_DELIVERY_IDENTITY_COMPATIBILITY_SUBJECT
                                       Grant subject; required by compatibility, refused by strict
  FI_FHIR_DELIVERY_IDENTITY_SECRET_DIR Directory of destination credential files
  FI_FHIR_DATABASE_*                   Shared PostgreSQL submission store

Examples:
  # Generate a deployment secret without writing it to shell history
  export FI_FHIR_GRAPHQL_BEARER_TOKEN="$(openssl rand -hex 32)"

  # Start after setting the remaining required environment above
  fi-fhir serve --port 8080

  # Production mode (no playground, no introspection)
  fi-fhir serve --no-playground --no-introspection --port 443

  # With custom timeouts
  fi-fhir serve --timeout 60s --max-depth 15

GraphQL Query Examples:
  query { health { status version } }

  mutation Preview($input: PreviewIntegrationMessageInput!) {
    previewIntegrationMessage(input: $input) {
      events { type payload }
      diagnostics { severity code message path }
      deliveries { destination { artifactId revisionId digest } status }
      integrationRevision { artifactId revisionId digest }
      artifactRevisions {
        source { artifactId revisionId digest }
        profile { artifactId revisionId digest }
        workflow { artifactId revisionId digest }
      }
      correlations { correlationId eventIds }
    }
  }`

func printServeUsage() {
	fmt.Println(serveUsage)
}
