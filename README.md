# sort-imports

A Go tool that automatically organizes imports in your Go source files.

## What it does

Scans a specified directory and sorts imports in all `.go` files into four groups:

1. **Standard library** - Go built-in packages
2. **Module imports** - Imports from your own module
3. **Third-party** - External dependencies
4. **Aliased imports** - Any imports with custom names

Each group is alphabetically sorted and separated by blank lines.

## Usage

```bash
# Scan current directory
go run main.go

# Scan specific directory
go run main.go -dir ./internal

# Ignore specific directories
go run main.go -ignore vendor,testdata

# Combine flags
go run main.go -dir ./cmd -ignore testdata,vendor
```

### Flags

- `-dir` - Directory to scan for Go files (default: current directory `.`)
- `-ignore` - Comma-separated list of directories to ignore (e.g., `vendor,testdata`)

The tool will:
- Read your module path from `go.mod`
- Process all `.go` files in the specified directory
- Skip ignored directories
- Reformat and save modified files
- Print the list of changed files

## Requirements

- Go toolchain installed
- Must be run from a directory with `go.mod`

## Example

**Before:**
```go
import (
    "github.com/third/party"
    "fmt"
    "mymodule/internal/pkg"
    alias "some/package"
)
```

**After:**
```go
import (
    "fmt"

    "mymodule/internal/pkg"

    "github.com/third/party"

    alias "some/package"
)
```
