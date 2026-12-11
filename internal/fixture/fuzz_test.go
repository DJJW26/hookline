package fixture

import (
	"bytes"
	"reflect"
	"testing"
)

func FuzzFixtureCodec(f *testing.F) {
	f.Add([]byte(`{"version":1,"method":"POST","path":"/a%2Fb","body":"","headers":{"X-Test":["café"]}}`))
	f.Add([]byte(`{"version":1,"method":"OPTIONS","path":"*","body":null}`))
	f.Add([]byte(`{"version":1,"method":"POST","path":"/","body":"x","headers":{"Invalid Header":["y"]}}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 64<<10 {
			t.Skip()
		}
		a, err := Decode(bytes.NewReader(raw))
		if err != nil {
			return
		}
		encoded, err := a.Encode()
		if err != nil {
			t.Fatal(err)
		}
		b, err := Decode(bytes.NewReader(encoded))
		if len(a.Headers) == 0 {
			a.Headers = nil
		}
		if err != nil || !reflect.DeepEqual(a, b) {
			t.Fatalf("fixture did not round-trip: %v", err)
		}
	})
}
