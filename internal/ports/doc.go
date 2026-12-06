// Package ports is the hexagonal boundary between domain code and I/O.
//
// It holds interfaces and plain values only. It does not import os, os/exec,
// net, net/http, io/fs, or adapter packages, and it exports no client or
// constructor. Concrete git, file, and process implementations live in
// internal/adapters and are wired in cmd.
package ports
