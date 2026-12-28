# cfg

A convenient, type-safe configuration library for Go that populates your structs from multiple sources including environment variables, command-line flags, JSON files, and more.

## Features

- **Multiple Providers**: Load configuration from environment variables, flags, JSON, or static values
- **Type Safety**: Automatic type conversion for primitive types, slices, maps, and custom types
- **Struct Tags**: Simple tag-based configuration using `env`, `flag`, `json` tags
- **Composable**: Chain multiple providers with fallback behavior
- **Extensible**: Create custom providers for any configuration source
- **CLI Support**: Built-in CLI framework with command hierarchies and help generation

## Quick Start

```go
package main

import (
  "context"
  "fmt"
  "os"

  "github.com/upfluence/cfg"
)

type Config struct {
  Host     string `env:"HOST" flag:"host"`
  Port     int    `env:"PORT" flag:"port"`
  Debug    bool   `env:"DEBUG" flag:"debug"`
  Timeout  time.Duration `env:"TIMEOUT" flag:"timeout"`
}

func main() {
  var c Config
  ctx := context.Background()

  if err := cfg.NewDefaultConfigurator().Populate(ctx, &c); err != nil {
    fmt.Fprintf(os.Stderr, "error: %s\n", err.Error())
    os.Exit(1)
  }

  fmt.Printf("Server: %s:%d (debug=%v, timeout=%s)\n",
    c.Host, c.Port, c.Debug, c.Timeout)
}
```

The default configurator uses both environment variables and command-line flags:

```bash
# Using environment variables
$ HOST=localhost PORT=8080 DEBUG=true TIMEOUT=30s ./app
Server: localhost:8080 (debug=true, timeout=30s)

# Using flags
$ ./app --host localhost --port 8080 --debug --timeout 30s
Server: localhost:8080 (debug=true, timeout=30s)

# Boolean flags support --no- prefix
$ ./app --host localhost --no-debug
Server: localhost: (debug=false, timeout=0s)
```

## Providers

### Environment Variables

The `env` provider reads from environment variables with automatic uppercasing and underscore conversion.

```go
type Config struct {
  APIKey    string `env:"API_KEY"`
  BaseURL   string `env:"BASE_URL"`
}
```

You can also use prefixed environment variables:

```go
provider := env.NewProvider("MYAPP") // Looks for MYAPP_* variables
configurator := cfg.NewConfigurator(provider)
```

### Command-Line Flags

The `flags` provider parses command-line arguments with support for short flags, equals syntax, and boolean negation.

```go
type Config struct {
  Verbose  bool   `flag:"verbose,v"`  // --verbose or -v
  Output   string `flag:"output,o"`   // --output file or -o file
  Force    bool   `flag:"force"`      // --force or --no-force
}
```

Supported formats:
- `--flag value`
- `--flag=value`
- `-f value`
- `--flag` (boolean true)
- `--no-flag` (boolean false)

### JSON Files

Load configuration from JSON files:

```go
file, _ := os.Open("config.json")
defer file.Close()

jsonProvider := json.NewProviderFromReader(file)
configurator := cfg.NewConfigurator(jsonProvider)
```

The JSON provider supports nested structures using dot notation:

```json
{
  "database": {
    "host": "localhost",
    "port": 5432
  }
}
```

```go
type Config struct {
  DBHost string `json:"database.host"`
  DBPort int    `json:"database.port"`
}
```

### Static Provider

Provide configuration from Go values directly:

```go
staticProvider := static.NewProvider(map[string]interface{}{
  "host": "localhost",
  "port": 8080,
})
configurator := cfg.NewConfigurator(staticProvider)
```

### Custom Providers

Create your own provider by implementing the `Provider` interface:

```go
type Provider interface {
  StructTag() string
  Provide(context.Context, string) (string, bool, error)
}
```

Example custom provider:

```go
type ConsulProvider struct{}

func (p *ConsulProvider) StructTag() string { return "consul" }

func (p *ConsulProvider) Provide(ctx context.Context, key string) (string, bool, error) {
  // Fetch from Consul
  value, err := consulClient.Get(key)
  if err == ErrNotFound {
    return "", false, nil
  }
  return value, true, err
}
```

## Provider Chaining

Providers are evaluated in order. The first provider that returns a value wins:

```go
configurator := cfg.NewConfigurator(
  flags.NewDefaultProvider(),    // Check flags first
  env.NewDefaultProvider(),       // Then environment variables
  jsonProvider,                   // Then JSON file
  staticProvider,                 // Finally defaults
)
```

## Supported Types

The library automatically handles type conversion for:

- **Primitives**: `string`, `bool`, all `int` and `float` types
- **Time**: `time.Duration` (via `time.ParseDuration`), `time.Time` (RFC3339 format)
- **Slices**: Comma-separated values (`"a,b,c"` → `[]string{"a", "b", "c"}`)
- **Maps**: Key-value pairs (`"k1=v1,k2=v2"` → `map[string]string{"k1": "v1", "k2": "v2"}`)
- **Nested Structs**: Dot notation for nested fields
- **Custom Types**: Any type implementing:
  - `json.Unmarshaler`
  - `encoding.TextUnmarshaler`
  - `interface { Parse(string) error }`

## Advanced Usage

### Configuration Options

```go
configurator := cfg.NewConfiguratorWithOptions(
  cfg.WithProviders(myProvider),
  cfg.IgnoreMissingTag,  // Don't error on fields without tags
)
```

### Default Values

Use the `default` struct tag to provide fallback values when no other provider
supplies one:

```go
type Config struct {
  Host    string `env:"HOST" flag:"host" default:"localhost"`
  Port    int    `env:"PORT" flag:"port" default:"8080"`
  Verbose bool   `env:"VERBOSE"          default:"false"`
}
```

The default provider has the lowest priority — any value from environment
variables, flags, or other providers takes precedence. It is included
automatically in `NewDefaultConfigurator`. Nested structs work as expected:
only fields with an explicit `default` tag receive a value.

### Required Fields

Use the `required` struct tag together with the `HonorRequired` option to
enforce that a field receives a value from at least one provider:

```go
type Config struct {
  APIKey string `env:"API_KEY" required:"true"`
  Debug  bool   `env:"DEBUG"`
}

configurator := cfg.NewConfiguratorWithOptions(
  cfg.WithProviders(env.NewDefaultProvider()),
  cfg.HonorRequired,
)

// Returns a *cfg.RequiredError if API_KEY is not set
err := configurator.Populate(ctx, &cfg)
```

The tag accepts any truthy value (`true`, `yes`, `y`, `1`, `t`).
Fields that receive a value from any provider — including the `default` tag —
satisfy the requirement. `HonorRequired` is turned on by default in
`NewDefaultConfigurator`.

### Nested Structs

```go
type Database struct {
  Host string `env:"DB_HOST" flag:"db-host"`
  Port int    `env:"DB_PORT" flag:"db-port"`
}

type Config struct {
  Database Database  // Automatically traversed
  AppName  string `env:"APP_NAME" flag:"app-name"`
}
```

### Custom Configurator

For more control, create a configurator without the default providers:

```go
configurator := cfg.NewConfigurator(
  myProvider1,
  myProvider2,
)
```

## CLI Framework

The `x/cli` package provides a framework for building CLI applications with automatic help generation:

```go
import "github.com/upfluence/cfg/x/cli"

type RunConfig struct {
  Host string `flag:"host,h"`
  Port int    `flag:"port,p"`
}

cmd := cli.StaticCommand{
  Help:     cli.HelpWriter(&RunConfig{}),
  Synopsis: cli.SynopsisWriter(&RunConfig{}),
  Execute: func(ctx context.Context, cctx cli.CommandContext) error {
    var cfg RunConfig
    // Configuration is automatically populated
    fmt.Printf("Running on %s:%d\n", cfg.Host, cfg.Port)
    return nil
  },
}

app := cli.NewApp(
  cli.WithName("myapp"),
  cli.WithCommand(cmd),
)
app.Run(context.Background())
```

### Shell completion

The apps built with a `cli.SubCommand` have a `completion` command. It completes the sub commands and the flags in bash and zsh:

```bash
# In ~/.bashrc
eval "$(myapp completion bash)"

# In ~/.zshrc, after compinit
eval "$(myapp completion zsh)"
```

The other apps expose the same scripts through a hidden command, to not conflict with their own arguments:

```bash
eval "$(myapp __completion zsh)"
```

The files and the directories are only suggested for the fields with a `complete` tag, and for the words following `--`:

```go
type Config struct {
  Input  string `arg:"input"    complete:"file"`
  Target string `complete:"dir" flag:"target"`
}
```

A configuration suggests the other values by implementing `cli.Completer`. It is populated with the default values of the command, the flags and the arguments already typed:

```go
type Config struct {
  Namespace string `flag:"n,namespace"`
  Name      string `arg:"name"`
}

func (c Config) Completions() map[string]cli.CompleteFunc {
  return map[string]cli.CompleteFunc{
    "namespace": cli.CompleteValues("production", "staging"),
    "name":      c.completeName,
  }
}

func (c Config) completeName(ctx context.Context, _ cli.CommandContext, prefix string) (cli.Completion, error) {
  names, err := listNames(ctx, c.Namespace, prefix)

  if err != nil {
    return cli.Completion{}, err
  }

  var res cli.Completion

  for _, name := range names {
    res.Candidates = append(res.Candidates, cli.Candidate{Value: name})
  }

  return res, nil
}
```

`cli.CompleteList` suggests the values of a comma separated list. The types with a fixed set of values do not need any function:

```go
type Level string

// CompletionValues suggests the values of the fields of type Level or []Level.
func (Level) CompletionValues() []string { return []string{"low", "high"} }
```

The functions of the embedded and nested structs are used too, so a configuration shared by many commands only defines them once. The words following `--` are completed by the function named `cli.PassthroughArgs`.

No value is suggested when the function fails or takes more than 3 seconds. The errors are displayed when the request is sent by hand:

```bash
myapp __complete --help=true -- zsh "myapp describe "
```

The flags are discovered from the `Help` and `Synopsis` of the commands, which are never executed by the completion. The binary has to be installed under the name given to `cli.WithName`.

## Contributing

Contributions are welcome! Please feel free to submit issues or pull requests.
