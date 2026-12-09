package main

import "strings"

type sample struct {
	name  string
	file  string
	fence string
	src   string
}

// ‵ stands in for a backtick
var tick = strings.NewReplacer("‵", "`")

var samples = []sample{
	{name: "Go", file: "cache.go", fence: "go", src: tick.Replace(goSrc)},
	{name: "JSON", file: "package.json", fence: "json", src: jsonSrc},
	{name: "TOML", file: "config.toml", fence: "toml", src: tomlSrc},
	{name: "Python", file: "jobs.py", fence: "python", src: pySrc},
	{name: "Markdown", file: "README.md", fence: "markdown", src: tick.Replace(mdSrc)},
}

var chromaStyles = []string{
	"monokai", "dracula", "github-dark", "onedark", "gruvbox",
	"nord", "solarized-dark", "kanagawa-wave", "github", "catppuccin-latte",
}

const goSrc = `// Package main runs a tiny TTL cache.
package main

import (
	"fmt"
	"sync"
	"time"
)

/*
Entry states:
	Fresh -> Stale -> Evicted
*/
type State uint8

const (
	Fresh State = iota
	Stale
	Evicted
)

const banner = ‵cache v1
  raw strings keep "quotes" and \n as-is‵

type Entry[V any] struct {
	Value   V         ‵json:"value"‵
	Expires time.Time ‵json:"expires,omitempty"‵
}

type Cache[K comparable, V any] struct {
	mu    sync.Mutex
	items map[K]Entry[V]
	ttl   time.Duration
}

func New[K comparable, V any](ttl time.Duration) *Cache[K, V] {
	return &Cache[K, V]{items: make(map[K]Entry[V]), ttl: ttl}
}

// Get returns the value while it is fresh.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || time.Now().After(e.Expires) {
		var zero V
		return zero, false
	}
	return e.Value, true
}

func (c *Cache[K, V]) Put(key K, v V) {
	c.mu.Lock()
	c.items[key] = Entry[V]{Value: v, Expires: time.Now().Add(c.ttl)}
	c.mu.Unlock()
}

func main() {
	c := New[string, float64](90 * time.Second)
	c.Put("pi", 3.14159)
	for i, r := range []rune{'π', '\t', 0x1F600} {
		fmt.Printf("%d: %q %v\n", i, r, len(c.items) > 0)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = 1e-3 + 2i }()
	<-done
	fmt.Println(banner, Fresh, Evicted)
}
`

const jsonSrc = `{
  "name": "matrix-syntax",
  "version": "1.0.0",
  "private": true,
  "license": null,
  "engines": { "go": ">=1.26", "chroma": "^2.27" },
  "keywords": ["tui", "tree-sitter", "chroma"],
  "limits": {
    "maxDepth": 512,
    "ratio": -0.75,
    "avogadro": 6.022e23
  },
  "escapes": "tab\tquote\"unicode\u00e9slash\/",
  "themes": [
    { "id": "tokyo-night", "dark": true, "accent": "#7aa2f7" },
    { "id": "github-light", "dark": false, "accent": "#0969da" }
  ],
  "grid": [[1, 2, 3], [4, 5, 6], []]
}
`

const tomlSrc = `# Service config
title = "matrix-syntax demo"
version = 2
enabled = true
ratio = 0.618
max_bytes = 16_777_216
mask = 0xff_ff
started = 2026-12-09T07:32:00Z
cutoff = 07:32:00

[server]
host = "127.0.0.1"
ports = [8080, 8081, 8443]
headers = { "X-Frame" = "deny", cache = "no-store" }

[server.tls]
cert = '/etc/ssl/demo.pem'
ciphers = [
  "TLS_AES_128_GCM_SHA256",
  "TLS_CHACHA20_POLY1305_SHA256", # trailing comma ok
]

[[themes]]
name = "Tokyo Night"
dark = true

[[themes]]
name = "GitHub Light"
dark = false

[motd]
text = """
Welcome to \"matrix\".
  Multi-line strings keep newlines."""
path = '''
C:\no\escapes\here'''
`

const pySrc = `"""Tiny async job runner.

Docstrings span lines, like Go raw strings.
"""
import asyncio
from dataclasses import dataclass, field
from typing import Callable

RETRIES: int = 3


@dataclass(order=True)
class Job:
    priority: int
    name: str = field(compare=False)
    tags: list[str] = field(default_factory=list)

    def label(self) -> str:
        return f"{self.name!r} (p={self.priority:>2})"


async def run(jobs: list[Job], work: Callable[[Job], int]) -> dict[str, int]:
    results = {}
    for job in sorted(jobs):
        for attempt in range(RETRIES):
            try:
                results[job.name] = work(job)
                break
            except (ValueError, KeyError) as err:
                print(f"retry {attempt + 1}: {err}")
                await asyncio.sleep(0.25 * 2 ** attempt)
    return results


if __name__ == "__main__":
    pattern = r"\d+\.\d*"  # raw string
    data = b"\x00\xff"
    evens = {n: n**2 for n in range(10) if n % 2 == 0}
    asyncio.run(run([Job(1, "build"), Job(0, "lint")], lambda j: len(j.name)))
`

const mdSrc = `# matrix-syntax

Highlighting for **CodeEditor** and **MarkdownWith**.

## Engines

- **Auto** uses Tree-sitter when a parser exists, Chroma otherwise
- **Tree-sitter** never falls back: fences without a parser stay plain
- **Chroma** lexes all of them

> Switch the engine and watch the python fence.

## Go

‵‵‵go
func greet(name string) string {
	return fmt.Sprintf("hi, %s", name) // TODO: i18n
}
‵‵‵

## JSON

‵‵‵json
{"engine": "tree-sitter", "langs": ["go", "json", "toml"], "cgo": false}
‵‵‵

## TOML

‵‵‵toml
[editor]
tab_size = 4
theme = "tokyo-night"
‵‵‵

## Python

‵‵‵python
def fib(n: int) -> int:
    return n if n < 2 else fib(n - 1) + fib(n - 2)
‵‵‵

---

Plain fences stay plain:

‵‵‵
no language, no colors
‵‵‵
`
