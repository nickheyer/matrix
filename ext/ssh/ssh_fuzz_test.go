package ssh

import "testing"

func FuzzSSHParsers(f *testing.F) {
	f.Add([]byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIK0y3w=="), "echo \"hello world\"")
	f.Add([]byte("# comment\n"), "deploy --flag 'a b' c\\ d")
	f.Add([]byte{}, "")

	f.Fuzz(func(_ *testing.T, authData []byte, cmd string) {
		_, _ = AuthorizedKeysCallback(authData)
		_ = splitCommand(cmd)

		st := NewSSHTerminal(nil)
		_ = st.handlePTYReqPayload(authData)
		_ = st.handleEnvPayload(authData)
		_ = st.handleWindowChangePayload(authData)
	})
}
