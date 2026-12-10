package render3d_test

import (
	"fmt"
	"strings"

	"github.com/nickheyer/matrix"
	"github.com/nickheyer/matrix/examples/3d/render3d"
	"github.com/nickheyer/matrix/internal/harness"
	"github.com/nickheyer/matrix/style"
	"github.com/nickheyer/matrix/term"
)

func Example() {
	mesh := render3d.Torus()
	var r render3d.Renderer
	pb := term.NewPixelBuffer(160, 100)
	stats := r.Render(pb, mesh, render3d.DefaultCamera(), render3d.Options{Samples: 2})

	center := pb.Pixel(80, 50)
	corner := pb.Pixel(0, 0)
	fmt.Println("rendered:", stats.Width, "x", stats.Height, "at", stats.Samples, "x", stats.Samples, "samples")
	fmt.Println("torus covers its middle:", center.IsSet())
	fmt.Println("background is transparent:", !corner.IsSet())
	// Output:
	// rendered: 160 x 100 at 2 x 2 samples
	// torus covers its middle: true
	// background is transparent: true
}

func ExampleDecode() {
	const obj = `
v 0 0 0
v 1 0 0
v 1 1 0
v 0 1 0
f 1 2 3 4
`
	mesh, err := render3d.Decode(strings.NewReader(obj), render3d.FormatOBJ)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%+v\n", mesh.Stats())
	// Output:
	// {Vertices:4 Triangles:2 Edges:4}
}

func ExampleDecodeError() {
	_, err := render3d.Decode(strings.NewReader("v 0 0 0\nf 1 2 3\n"), render3d.FormatOBJ)
	fmt.Println(err)
	// Output:
	// OBJ line 2: vertex index 2 out of range (1 defined)
}

func ExampleStore() {
	store, err := render3d.NewStore("")
	if err != nil {
		panic(err)
	}
	if _, err := store.Add("Spare cube", render3d.Cube()); err != nil {
		panic(err)
	}
	for _, m := range store.Models() {
		fmt.Println(m.ID, m.Builtin, m.Stats.Triangles)
	}
	// Output:
	// torus true 5184
	// cube true 12
	// octahedron true 8
	// bunny true 370
	// spare-cube false 12
}

func ExampleMethod_Resolve() {
	kitty := term.Capabilities{KittyGraphics: true}
	plain := term.Capabilities{}
	fmt.Println(render3d.MethodAuto.Resolve(kitty), render3d.MethodAuto.Resolve(plain))
	fmt.Println(render3d.MethodBraille.PixelAspect(plain), render3d.MethodQuadrant.PixelAspect(plain))
	// Output:
	// Kitty Half blocks
	// 1 0.5
}

func ExampleViewport() {
	mesh := render3d.Bunny()
	app := func(c *matrix.Ctx) matrix.Node {
		cam, setCam := matrix.UseState(c, render3d.DefaultCamera())
		return matrix.Box(matrix.HostProps{Style: style.Style{Width: style.Pct(100), Height: style.Pct(100)}},
			render3d.Viewport(render3d.ViewportProps{
				Mesh:     mesh,
				Method:   render3d.MethodBraille,
				Shading:  render3d.Wireframe,
				Camera:   &cam,
				OnCamera: setCam,
			}))
	}
	h, err := harness.New(app, 60, 20)
	if err != nil {
		panic(err)
	}
	defer h.Close()
	braille := strings.ContainsFunc(h.ScreenText(), func(r rune) bool { return r > 0x2800 && r <= 0x28FF })
	fmt.Println("drawn in Braille:", braille)
	// Output:
	// drawn in Braille: true
}
