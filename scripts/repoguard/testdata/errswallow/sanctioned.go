package p

import "os"

func snapshot(tmp string, f *os.File) error {
	if err := write(f); err != nil {
		return err
	}
	_ = f.Close()      //nolint:errcheck // content written by git bundle create
	_ = os.Remove(tmp) //nolint:errcheck // best-effort removal of the snapshot temp
	return nil
}

func write(f *os.File) error { return nil }

func logErr(err error) {
	if err != nil {
		println(err)
	}
}

func warn(msg string) {
	_, _ = fmt.Fprintf(os.Stderr, "%s\n", msg)
}
