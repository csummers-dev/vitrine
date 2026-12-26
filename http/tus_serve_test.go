package fbhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/afero"

	"github.com/csummers-dev/vitrine/v4/settings"
	"github.com/csummers-dev/vitrine/v4/users"
)

// tusServe runs upload handlers as a signed-in user whose files are in fs.
func tusServe(t *testing.T, fs afero.Fs) func(handleFunc, *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	st, _, _ := newAuthzStorage(t)
	if err := st.Settings.Save(&settings.Settings{Key: authzSigningKey, FileMode: 0o640, DirMode: 0o750}); err != nil {
		t.Fatal(err)
	}
	u := &users.User{
		Username: "uploader", Password: "pw", Scope: "/",
		// Hiding dotfiles must not get in the way of the partial file.
		HideDotfiles: true,
		Perm:         users.Permissions{Create: true, Modify: true, Delete: true},
	}
	if err := st.Users.Save(u); err != nil {
		t.Fatal(err)
	}
	st.Users = &customFSUser{Store: st.Users, fs: fs}
	token := mintToken(t, u, authzSigningKey)
	return func(h handleFunc, r *http.Request) *httptest.ResponseRecorder {
		r.Header.Set("X-Auth", token)
		rec := httptest.NewRecorder()
		handle(h, "", st, nil, nil, &settings.Server{}).ServeHTTP(rec, r)
		return rec
	}
}
