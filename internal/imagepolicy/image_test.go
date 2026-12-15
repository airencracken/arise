package imagepolicy

import "testing"

func TestPMSBuildOwnership(t *testing.T) {
	builder := &Builder{UID: 250, GID: 251}
	for _, tc := range []struct {
		builder                    *Builder
		uid, gid, wantUID, wantGID int
	}{
		{nil, 250, 251, 250, 251},
		{builder, 250, 251, 0, 0},
		{builder, 250, 10, 0, 10},
		{builder, 20, 251, 20, 0},
		{builder, 251, 250, 251, 250},
	} {
		uid, gid := tc.builder.Ownership(tc.uid, tc.gid)
		if uid != tc.wantUID || gid != tc.wantGID {
			t.Errorf("%+v: got %d:%d", tc, uid, gid)
		}
	}
}
