package autoenv_test

import (
	"fmt"
	"time"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

func ExampleLoad() {
	var cfg struct {
		Host     string        `json:"host"`
		Port     int           `json:"port" default:"8080"`
		Timeout  time.Duration `json:"request_timeout" default:"15s"`
		Features []string      `json:"features"`
	}

	// Without an env tag, a variable is named after the json tag: host is HOST.
	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{
		"HOST":            "example.com",
		"FEATURES":        "search, export",
		"REQUEST_TIMEOUT": "",
	}))

	fmt.Println(err, cfg.Host, cfg.Port, cfg.Timeout, cfg.Features)
	// Output: <nil> example.com 8080 15s [search export]
}

func ExampleLoad_document() {
	var cfg struct {
		HTTP struct {
			Port int `env:"HTTP_PORT" yaml:"port" default:"8080"`
		} `yaml:"http"`
		Token string `env:"API_TOKEN"` // a secret: no yaml tag, so a document cannot hold it
	}
	// The caller decodes its YAML file; a map literal stands for it here.
	document := map[string]any{"http": map[string]any{"port": 9090}}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"API_TOKEN": "t"}),
		autoenv.WithDocument(document, "yaml"),
		autoenv.WithStrictDocument())

	fmt.Println(err, cfg.HTTP.Port)
	// Output: <nil> 9090
}

func ExampleLoad_missing() {
	var cfg struct {
		DatabaseURL string `env:"DATABASE_URL" required:"true"`
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

	fmt.Println(err)
	fmt.Println(fault.Is(err, autoenv.ErrMissing))
	// Output:
	// 91503 A required setting is missing variable=DATABASE_URL field=DatabaseURL
	// true
}
