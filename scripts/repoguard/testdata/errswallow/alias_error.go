package p

import "os"

type opError = error

func ignore(err opError) { _ = err }

func use(path string) { ignore(os.Remove(path)) }
