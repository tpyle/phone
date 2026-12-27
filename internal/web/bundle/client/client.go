// Package client compiles TypeScript for the browser with esbuild. It is used
// at development time only and is not part of the server.
package client

import (
	"errors"
	"fmt"

	"github.com/evanw/esbuild/pkg/api"
)

// Build bundles and minifies a TypeScript entry point. The output depends only
// on the sources and the version of esbuild. Types are not checked.
func Build(entry string) ([]byte, error) {
	result := api.Build(api.BuildOptions{
		EntryPoints:       []string{entry},
		Bundle:            true,
		MinifyWhitespace:  true,
		MinifyIdentifiers: true,
		MinifySyntax:      true,
		Format:            api.FormatIIFE,
		Target:            api.ES2020,
		Charset:           api.CharsetASCII,
	})
	var errs []error
	for _, m := range result.Errors {
		if m.Location != nil {
			errs = append(errs, fmt.Errorf("%s:%d: %s", m.Location.File, m.Location.Line, m.Text))
		} else {
			errs = append(errs, errors.New(m.Text))
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	if len(result.OutputFiles) != 1 {
		return nil, fmt.Errorf("expected one output file, got %d", len(result.OutputFiles))
	}
	return result.OutputFiles[0].Contents, nil
}
