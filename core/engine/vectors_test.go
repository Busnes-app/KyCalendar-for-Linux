package engine

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/Busnes-app/kycalendar/mobile"
)

// The pinned Calendar core must split objects exactly as KyCalendar's own vectors say.
func TestVectorsMatchThePinnedCore(t *testing.T) {
	raw, err := os.ReadFile("testdata/v2-split.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Name, Source, Object, Skeleton string
		Base                           string `json:"base_container"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, v := range vectors {
		if v.Source != "holder" {
			continue // the exported core splits for a holder only
		}
		ran++
		sp, err := mobile.SplitObject([]byte(v.Object))
		if err != nil {
			t.Errorf("%s: %v", v.Name, err)
			continue
		}
		if string(sp.Skeleton()) != v.Skeleton {
			t.Errorf("%s: skeleton differs", v.Name)
		}
		if want, err := hex.DecodeString(v.Base); err != nil || !bytes.Equal(sp.Base(), want) {
			t.Errorf("%s: base container differs", v.Name)
		}
		sp.Close()
	}
	if ran == 0 {
		t.Fatal("no vector ran")
	}
}
