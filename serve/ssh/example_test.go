package ssh_test

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/nickheyer/matrix"
	matrixssh "github.com/nickheyer/matrix/serve/ssh"
	"golang.org/x/crypto/ssh"
)

func ExampleStaticHandler() {
	app := func(c *matrix.Ctx) matrix.Node {
		sess := matrixssh.UseSession(c)
		user := "guest"
		if sess != nil {
			user = sess.User
		}
		return matrix.Text("Welcome, " + user)
	}

	srv, err := matrixssh.NewServer(
		matrixssh.StaticHandler(app, matrix.WithTitle("Matrix SSH")),
		matrixssh.Config{
			AutoGenerateHostKey: true,
			NoClientAuth:        true,
			MaxSessions:         64,
		},
	)
	if err != nil {
		panic(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		panic(err)
	}
	fmt.Println("served:", <-errCh == matrixssh.ErrServerClosed)
	// Output:
	// served: true
}

func ExampleAuthorizedKeysCallback() {
	signer, err := matrixssh.GenerateEd25519Signer()
	if err != nil {
		panic(err)
	}
	authKeys := ssh.MarshalAuthorizedKey(signer.PublicKey())

	cb, err := matrixssh.AuthorizedKeysCallback(authKeys)
	if err != nil {
		panic(err)
	}
	fmt.Println("callback ready:", cb != nil)
	// Output:
	// callback ready: true
}
