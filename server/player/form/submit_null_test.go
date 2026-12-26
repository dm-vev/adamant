package form

import (
	"testing"

	"github.com/dm-vev/adamant/server/world"
)

type testMenuCloser struct {
	First     Button
	submitted bool
	closed    bool
}

func (m *testMenuCloser) Submit(Submitter, Button, *world.Tx) { m.submitted = true }
func (m *testMenuCloser) Close(Submitter, *world.Tx)          { m.closed = true }

type testModalCloser struct {
	Yes       Button
	No        Button
	submitted bool
	closed    bool
}

func (m *testModalCloser) Submit(Submitter, Button, *world.Tx) { m.submitted = true }
func (m *testModalCloser) Close(Submitter, *world.Tx)          { m.closed = true }

type testCustomCloser struct {
	Toggle    Toggle
	submitted bool
	closed    bool
}

func (c *testCustomCloser) Submit(Submitter, *world.Tx) { c.submitted = true }
func (c *testCustomCloser) Close(Submitter, *world.Tx)  { c.closed = true }

func TestSubmitJSONNullAndEmptyCloseForms(t *testing.T) {
	for _, payload := range [][]byte{nil, {}, []byte("null"), []byte("  null\n")} {
		menuSub := &testMenuCloser{First: NewButton("One", "")}
		if err := NewMenu(menuSub, "Menu").SubmitJSON(payload, nil, nil); err != nil {
			t.Fatalf("Menu.SubmitJSON(%q) error = %v", payload, err)
		}
		if menuSub.submitted || !menuSub.closed {
			t.Fatalf("Menu.SubmitJSON(%q) submitted=%v closed=%v, want false, true", payload, menuSub.submitted, menuSub.closed)
		}

		modalSub := &testModalCloser{Yes: YesButton(), No: NoButton()}
		if err := NewModal(modalSub, "Modal").SubmitJSON(payload, nil, nil); err != nil {
			t.Fatalf("Modal.SubmitJSON(%q) error = %v", payload, err)
		}
		if modalSub.submitted || !modalSub.closed {
			t.Fatalf("Modal.SubmitJSON(%q) submitted=%v closed=%v, want false, true", payload, modalSub.submitted, modalSub.closed)
		}

		customSub := &testCustomCloser{Toggle: NewToggle("Flag", false)}
		if err := New(customSub, "Custom").SubmitJSON(payload, nil, nil); err != nil {
			t.Fatalf("Custom.SubmitJSON(%q) error = %v", payload, err)
		}
		if customSub.submitted || !customSub.closed {
			t.Fatalf("Custom.SubmitJSON(%q) submitted=%v closed=%v, want false, true", payload, customSub.submitted, customSub.closed)
		}
	}
}
