package session

import (
	"testing"

	"github.com/dm-vev/adamant/net/bedrock/proto"
	mc "github.com/dm-vev/adamant/net/bedrock/proto/v2259"
	"github.com/dm-vev/adamant/server/player/form"
	"github.com/dm-vev/adamant/server/world"
)

type recordingModalForm struct {
	gotData [][]byte
}

func (f *recordingModalForm) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }
func (f *recordingModalForm) SubmitJSON(b []byte, _ form.Submitter, _ *world.Tx) error {
	f.gotData = append(f.gotData, b)
	return nil
}

func TestModalFormResponseCancelsOnNullAndCancelReason(t *testing.T) {
	cases := []struct {
		name string
		pk   *mc.ModalFormResponsePacket
	}{
		{name: "unset", pk: &mc.ModalFormResponsePacket{FormID: 1}},
		{name: "empty", pk: &mc.ModalFormResponsePacket{FormID: 1, ResponseData: proto.Optional[[]byte]{Set: true, Val: []byte{}}}},
		{name: "null", pk: &mc.ModalFormResponsePacket{FormID: 1, ResponseData: proto.Optional[[]byte]{Set: true, Val: []byte(" null ")}}},
		{name: "cancel_reason", pk: &mc.ModalFormResponsePacket{FormID: 1, ResponseData: proto.Optional[[]byte]{Set: true, Val: []byte("0")}, CancelReason: proto.Optional[uint8]{Set: true, Val: mc.ModalFormCancelReasonUserClosed}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rf := &recordingModalForm{}
			h := &ModalFormResponseHandler{forms: map[uint32]form.Form{1: rf}}
			if err := h.Handle(tc.pk, nil, nil, nil); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			if len(rf.gotData) != 1 || rf.gotData[0] != nil {
				t.Fatalf("SubmitJSON received %q, want single nil", rf.gotData)
			}
			// Stale/duplicate cancel packet for unknown form ID is ignored cleanly.
			if err := h.Handle(tc.pk, nil, nil, nil); err != nil {
				t.Fatalf("duplicate Handle() error = %v", err)
			}
		})
	}
}
