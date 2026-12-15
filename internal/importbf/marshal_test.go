package importbf

import "testing"

func TestMarshalLineError_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	if marshalLine(make(chan int)) != "" {
		t.Fatal("marshal error must print an empty line")
	}
}
