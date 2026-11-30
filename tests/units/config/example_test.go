package config_test

import (
	"fmt"
	"os"
	"path/filepath"

	"go.g3deon.com/pkgs/config"
)

// exampleTree makes a project directory whose configs/api/dev.yml holds content, and answers it
// and a function that removes it.
func exampleTree(content string) (dir string, remove func()) {
	dir, err := os.MkdirTemp("", "config-example")
	if err != nil {
		panic(err)
	}
	file := filepath.Join(dir, "configs", "api", "dev.yml")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		panic(err)
	}
	return dir, func() { os.RemoveAll(dir) }
}

func ExampleLoad() {
	dir, remove := exampleTree("http:\n  port: 9090\n")
	defer remove()

	var cfg struct {
		HTTP struct {
			Port int `yaml:"port" default:"8080"`
		} `yaml:"http"`
		Database struct {
			URL string `env:"DATABASE_URL"`
		}
	}
	err := config.Load("api", &cfg,
		config.WithWorkingDir(dir),
		config.WithEnvironment(map[string]string{"APP_ENV": "development", "DATABASE_URL": "postgres://dev"}))
	if err != nil {
		fmt.Println(err)
		return
	}

	fmt.Println(cfg.HTTP.Port, cfg.Database.URL)
	// Output: 9090 postgres://dev
}

func ExampleLoadPart() {
	dir, remove := exampleTree("http:\n  port: 9090\ndatabase:\n  pool: 5\n")
	defer remove()

	// A command that only needs the database reads that section; the rest of the file is checked
	// but not required to match this struct.
	var database struct {
		Pool int `yaml:"pool" default:"10"`
	}
	err := config.LoadPart("api", "database", &database,
		config.WithWorkingDir(dir),
		config.WithEnvironment(map[string]string{"APP_ENV": "development"}))
	if err != nil {
		fmt.Println(err)
		return
	}

	fmt.Println(database.Pool)
	// Output: 5
}

func ExamplePurpose() {
	fmt.Println(config.Purpose("database.url"))
	// Output: config:database.url
}
