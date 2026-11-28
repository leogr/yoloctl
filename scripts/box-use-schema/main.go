// This test tool lives in a separate module because the OpenShell helper
// embeds the root go.mod and go.sum. See cmd/yoloctl/box_use_contract_test.go.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func main() {
	strict := flag.Bool("strict", false, "reject fields outside the current producer schema")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: box-use-schema [-strict] SCHEMA < RECORD")
		os.Exit(2)
	}
	if err := validate(flag.Arg(0), *strict, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func validate(path string, strict bool, input io.Reader) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		return err
	}
	obj, ok := doc.(map[string]any)
	if !ok {
		return errors.New("expected schema object")
	}
	id, ok := obj["$id"].(string)
	if !ok || id == "" {
		return errors.New("schema has no ID")
	}
	if strict {
		closeObjects(obj)
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	if err := compiler.AddResource(id, obj); err != nil {
		return err
	}
	schema, err := compiler.Compile(id)
	if err != nil {
		return err
	}
	record, err := jsonschema.UnmarshalJSON(input)
	if err != nil {
		return err
	}
	return schema.Validate(record)
}

// Keep additive fields compatible for consumers and check the producer
// against a closed copy of the same object schemas, including nested ones.
func closeObjects(node any) {
	switch value := node.(type) {
	case map[string]any:
		for _, child := range value {
			closeObjects(child)
		}
		if value["type"] == "object" {
			value["unevaluatedProperties"] = false
		}
	case []any:
		for _, child := range value {
			closeObjects(child)
		}
	}
}
