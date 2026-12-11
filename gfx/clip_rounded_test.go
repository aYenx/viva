package gfx

import (
	"math"
	"testing"
)

// A fill that reaches into the corners of a rounded clip is cut to the rounded shape: it covers
// the area of the rounded rectangle, a little less than the square one by the four corners.
func TestClipRoundedCutsTheCornersOfAFill(t *testing.T) {
	const side, radius = 100, 20
	var canvas Canvas
	canvas.ClipRounded(Rect{X: 10, Y: 10, Width: side, Height: side}, radius)
	canvas.Fill(Rect{X: 0, Y: 0, Width: 200, Height: 200}, Color{Alpha: 1})
	canvas.Unclip()
	if len(canvas.Rectangles()) != 0 {
		t.Fatalf("a fill over the corners was kept as %d rectangles, want it cut into triangles", len(canvas.Rectangles()))
	}
	want := float64(side*side) - (4-math.Pi)*radius*radius
	got := triangleArea(canvas.Triangles())
	// The corners are chords of an arc, so the area is a hair under the circle's.
	if got > want+0.5 || got < want*0.99 {
		t.Fatalf("the cut fill covers %.1f, want about %.1f", got, want)
	}
	for _, triangle := range canvas.Triangles() {
		for _, p := range triangle.Points {
			if p.X < 10-1e-3 || p.X > 110+1e-3 || p.Y < 10-1e-3 || p.Y > 110+1e-3 {
				t.Fatalf("a corner %v lies outside the clip", p)
			}
		}
	}
}

// A fill that stays clear of the corners is recorded as it was, and so is any fill once the clip
// has closed.
func TestClipRoundedLeavesFillsClearOfTheCornersAlone(t *testing.T) {
	var canvas Canvas
	canvas.ClipRounded(Rect{Width: 100, Height: 100}, 20)
	canvas.Fill(Rect{X: 0, Y: 30, Width: 100, Height: 40}, Color{Alpha: 1}) // between the corners
	canvas.Unclip()
	canvas.Fill(Rect{Width: 100, Height: 100}, Color{Alpha: 1})
	if len(canvas.Rectangles()) != 2 || len(canvas.Triangles()) != 0 {
		t.Fatalf("%d rectangles and %d triangles, want 2 and 0", len(canvas.Rectangles()), len(canvas.Triangles()))
	}
}

// Of nested clips the innermost rounded one rounds, and a plain clip inside it does not undo it.
func TestClipRoundedSurvivesAPlainClipInsideIt(t *testing.T) {
	var canvas Canvas
	canvas.ClipRounded(Rect{Width: 100, Height: 100}, 20)
	canvas.Clip(Rect{Width: 100, Height: 100})
	canvas.Fill(Rect{Width: 100, Height: 100}, Color{Alpha: 1})
	if len(canvas.Rectangles()) != 0 || len(canvas.Triangles()) == 0 {
		t.Fatal("a plain clip inside a rounded one stopped the corners from being cut")
	}
}

// A triangle the clip covers comes back as it went in, corners and edge mask
// both; one the clip misses comes back not at all. Neither walks the outline.
func TestIconClipTriangleKeptWholeOrDropped(t *testing.T) {
	shape := roundedShape(Rect{Width: 100, Height: 100}, 20)
	inside := [3]Point{{X: 40, Y: 40}, {X: 60, Y: 40}, {X: 50, Y: 60}}
	var pieces [][3]Point
	var masks []uint8
	shape.eachTriangle(inside, 2, func(piece [3]Point, edges uint8, _ [3][3]float32) {
		pieces = append(pieces, piece)
		masks = append(masks, edges)
	})
	if len(pieces) != 1 || pieces[0] != inside || masks[0] != 2 {
		t.Fatalf("a covered triangle came back as %v with edges %v, want itself with 2", pieces, masks)
	}
	outside := [3]Point{{X: 120, Y: 120}, {X: 140, Y: 120}, {X: 130, Y: 140}}
	emitted := 0
	shape.eachTriangle(outside, 2, func([3]Point, uint8, [3][3]float32) { emitted++ })
	if emitted != 0 {
		t.Fatalf("a triangle clear of the clip emitted %d pieces, want 0", emitted)
	}
}

// Every corner of a cut piece lies inside the shape, and the pieces cover less
// than the source triangle but more than nothing.
func TestIconClipTrianglePiecesStayInsideTheShape(t *testing.T) {
	shape := roundedShape(Rect{Width: 100, Height: 100}, 20)
	triangle := [3]Point{{X: 5, Y: 5}, {X: 60, Y: 5}, {X: 5, Y: 60}}
	covered := 0.0
	shape.eachTriangle(triangle, 0, func(piece [3]Point, _ uint8, _ [3][3]float32) {
		for _, point := range piece {
			for index := 0; index < shape.count; index++ {
				a := shape.points[index]
				b := shape.points[(index+1)%shape.count]
				// A corner a cut makes lands on the boundary, and float32 rounding
				// can put it a hair outside, so the test allows more slack than
				// the clip itself does.
				cross := (float64(b.X)-float64(a.X))*(float64(point.Y)-float64(a.Y)) -
					(float64(b.Y)-float64(a.Y))*(float64(point.X)-float64(a.X))
				if shape.sign*cross < -1e-3 {
					t.Fatalf("a corner %v of a piece lies outside the clip", point)
				}
			}
		}
		covered += triangleArea([]Triangle{{Points: piece}})
	})
	source := triangleArea([]Triangle{{Points: triangle}})
	if covered <= 0 || covered >= source {
		t.Fatalf("the pieces cover %.1f of a triangle worth %.1f, want it cut down", covered, source)
	}
}

func BenchmarkClipRoundedCornerFill(b *testing.B) {
	var canvas Canvas
	bounds := Rect{Width: 300, Height: 200}
	b.ReportAllocs()
	for range b.N {
		canvas.Reset()
		canvas.ClipRounded(bounds, 8)
		canvas.Fill(Rect{Width: 300, Height: 40}, Color{Alpha: 1})
		canvas.Unclip()
	}
}

// A fill under a rounded clip is a fan of triangles that meet the shape three
// ways: wholly inside, across a cut, and clear of it. The first is by far the
// most common, and it must not cost a pass over the outline.
func BenchmarkIconClipTriangle(b *testing.B) {
	shape := roundedShape(Rect{Width: 100, Height: 100}, 20)
	tests := []struct {
		name   string
		points [3]Point
	}{
		{"inside", [3]Point{{X: 40, Y: 40}, {X: 60, Y: 40}, {X: 50, Y: 60}}},
		{"cut", [3]Point{{X: 80, Y: 80}, {X: 120, Y: 80}, {X: 100, Y: 120}}},
		{"outside", [3]Point{{X: 120, Y: 120}, {X: 140, Y: 120}, {X: 130, Y: 140}}},
	}
	for _, test := range tests {
		b.Run(test.name, func(b *testing.B) {
			emitted := 0
			emit := func([3]Point, uint8, [3][3]float32) { emitted++ }
			b.ReportAllocs()
			for b.Loop() {
				shape.eachTriangle(test.points, 0, emit)
			}
			if emitted == 0 && test.name != "outside" {
				b.Fatal("the triangle emitted nothing")
			}
		})
	}
}
