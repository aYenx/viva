package gfx

import "math"

// iconClipMaxPoints bounds a clip polygon: a triangle clipped by a rounded
// rectangle or circle has at most three corners plus the shape's own.
const iconClipMaxPoints = 40

// iconClipShape is a convex clip polygon in canvas coordinates, in order.
type iconClipShape struct {
	points [iconClipMaxPoints]Point
	count  int
	// sign is the polygon's winding: +1 or -1 by the sign of its signed area,
	// and 0 for a shape with no area. It is fixed when the shape is built, so
	// clipping a triangle does not walk the outline to recover it.
	sign float64
}

// iconClipVertex is one corner of a clipped triangle. boundary says the edge to
// the next corner lies on the source triangle's outer edge and must be
// feathered; an edge made by the clip is interior.
type iconClipVertex struct {
	point    Point
	boundary bool
	// weights are the vertex's barycentric coordinates in the source triangle,
	// so a gradient is interpolated at a cut's corners as at the source's.
	weights [3]float32
}

// iconClipPolygon is a convex intermediate polygon for one clipping pass.
type iconClipPolygon struct {
	vertices [iconClipMaxPoints]iconClipVertex
	count    int
}

func (polygon *iconClipPolygon) add(point Point, boundary bool, weights [3]float32) {
	if polygon.count < len(polygon.vertices) {
		polygon.vertices[polygon.count] = iconClipVertex{point: point, boundary: boundary, weights: weights}
		polygon.count++
	}
}

// finish fixes the winding of a shape once it is built.
func (shape *iconClipShape) finish() {
	shape.sign = 0
	if area := shape.signedArea(); area != 0 {
		shape.sign = 1
		if area < 0 {
			shape.sign = -1
		}
	}
}

// iconClipShapeAt places clip, given in an icon's view box, into the canvas
// through place.
func iconClipShapeAt(clip IconClip, units iconUnits, place iconPlacement) iconClipShape {
	var shape iconClipShape
	bounds := clip.Bounds
	if bounds.Width <= 0 || bounds.Height <= 0 {
		return shape
	}
	radius := min(max(clip.Radius, 0), min(bounds.Width, bounds.Height)/2)
	add := func(point Point) {
		if shape.count < len(shape.points) {
			local := units.point(point)
			shape.points[shape.count] = place.apply(local)
			shape.count++
		}
	}
	if radius <= 0 {
		add(Point{X: bounds.X, Y: bounds.Y})
		add(Point{X: bounds.X + bounds.Width, Y: bounds.Y})
		add(Point{X: bounds.X + bounds.Width, Y: bounds.Y + bounds.Height})
		add(Point{X: bounds.X, Y: bounds.Y + bounds.Height})
		shape.finish()
		return shape
	}

	// A half-pixel arc chord is below what the eye resolves at the sizes an icon
	// is painted; six steps per corner are enough at 96px and stay cheap at 16.
	const steps = 6
	corners := [...]struct {
		x, y     float64
		from, to float64
	}{
		{float64(bounds.X + bounds.Width - radius), float64(bounds.Y + radius), -math.Pi / 2, 0},
		{float64(bounds.X + bounds.Width - radius), float64(bounds.Y + bounds.Height - radius), 0, math.Pi / 2},
		{float64(bounds.X + radius), float64(bounds.Y + bounds.Height - radius), math.Pi / 2, math.Pi},
		{float64(bounds.X + radius), float64(bounds.Y + radius), math.Pi, 3 * math.Pi / 2},
	}
	for _, corner := range corners {
		for step := 0; step <= steps; step++ {
			angle := corner.from + (corner.to-corner.from)*float64(step)/steps
			add(Point{
				X: float32(corner.x + float64(radius)*math.Cos(angle)),
				Y: float32(corner.y + float64(radius)*math.Sin(angle)),
			})
		}
	}
	shape.finish()
	return shape
}

// clips reports whether the shape has an area to clip to.
func (shape *iconClipShape) clips() bool {
	return shape.count >= 3 && shape.sign != 0
}

// signedArea is twice the polygon's signed area. Its sign says which side of a
// directed edge is inside.
func (shape *iconClipShape) signedArea() float64 {
	total := 0.0
	for index := 0; index < shape.count; index++ {
		a, b := shape.points[index], shape.points[(index+1)%shape.count]
		total += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
	}
	return total
}

// Where a triangle sits against the convex shape.
const (
	iconTriangleCrossing = iota
	iconTriangleInside
	iconTriangleOutside
)

// classifyTriangle reports whether the triangle lies wholly inside the shape,
// wholly beyond one of its edges, or across a boundary. The two settled answers
// are the common ones for an icon under a clip: the clip either covers the
// glyph or cuts a corner off it.
func (shape *iconClipShape) classifyTriangle(points [3]Point) int {
	inside := true
	for index := 0; index < shape.count; index++ {
		a := shape.points[index]
		next := index + 1
		if next == shape.count {
			next = 0
		}
		b := shape.points[next]
		within := 0
		for _, point := range points {
			if insideIconClip(a, b, point, shape.sign) {
				within++
			}
		}
		if within == 0 {
			return iconTriangleOutside
		}
		if within < 3 {
			inside = false
		}
	}
	if inside {
		return iconTriangleInside
	}
	return iconTriangleCrossing
}

// iconTriangleDropped reports whether the fan would drop a triangle that needs
// no clipping: a repeated corner, a sliver, or a point that is not finite.
func iconTriangleDropped(points [3]Point) bool {
	for index := range points {
		if samePoint(points[index], points[(index+1)%3]) {
			return true
		}
	}
	if !clipFiniteArea(points[0], points[1], points[2]) {
		return true
	}
	cross := (points[1].X-points[0].X)*(points[2].Y-points[0].Y) -
		(points[1].Y-points[0].Y)*(points[2].X-points[0].X)
	return cross > -1e-5 && cross < 1e-5
}

// eachTriangle clips one triangle to the shape and emits the pieces. A triangle
// wholly inside comes back unchanged; the pieces tile the part that overlaps.
func (shape *iconClipShape) eachTriangle(
	points [3]Point,
	edges uint8,
	emit func([3]Point, uint8, [3][3]float32),
) {
	if !shape.clips() {
		return
	}
	switch shape.classifyTriangle(points) {
	case iconTriangleOutside:
		// No edge of the triangle crosses the shape, so nothing of it is left.
		return
	case iconTriangleInside:
		// Every pass would copy the triangle onto itself and the fan would hand
		// it back corner for corner: emit it as it stands instead.
		if iconTriangleDropped(points) {
			return
		}
		emit(points, edges, [3][3]float32{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}})
		return
	}
	// Two polygons alternate as the passes consume edges. Indexing them keeps
	// the swap free: assigning one iconClipPolygon to another copies its whole
	// fixed vertex array, once per edge and per triangle.
	var polygons [2]iconClipPolygon
	current := 0
	for index := range points {
		var weights [3]float32
		weights[index] = 1
		polygons[current].add(points[index], edges>>index&1 != 0, weights)
	}
	for index := 0; index < shape.count; index++ {
		a := shape.points[index]
		next := index + 1
		if next == shape.count {
			next = 0
		}
		b := shape.points[next]
		cur := &polygons[current]
		if cur.count == 0 {
			return
		}
		// A pass over an edge that leaves every corner inside copies the polygon
		// onto itself. Testing the corners is cheaper than copying them, and a
		// cut triangle usually has only one or two edges that reach it.
		cut := false
		for vertex := 0; vertex < cur.count; vertex++ {
			if !insideIconClip(a, b, cur.vertices[vertex].point, shape.sign) {
				cut = true
				break
			}
		}
		if !cut {
			continue
		}
		out := &polygons[1-current]
		out.count = 0
		for vertex := 0; vertex < cur.count; vertex++ {
			from := &cur.vertices[vertex]
			to := &cur.vertices[(vertex+1)%cur.count]
			fromInside := insideIconClip(a, b, from.point, shape.sign)
			toInside := insideIconClip(a, b, to.point, shape.sign)
			if fromInside {
				out.add(from.point, from.boundary, from.weights)
				if !toInside {
					point, u := iconClipIntersection(a, b, from, to)
					out.add(point, false, iconClipWeights(from.weights, to.weights, u))
				}
			} else if toInside {
				point, u := iconClipIntersection(a, b, from, to)
				out.add(point, from.boundary, iconClipWeights(from.weights, to.weights, u))
			}
		}
		current = 1 - current
	}
	// A cut cannot reconstruct the opposite edge from its new corners, so the
	// stroke quad flag describes the original corners and is cleared here.
	emitIconClipTriangles(&polygons[current], 0, emit)
}

// iconClipWeights interpolates barycentric weights along from→to.
func iconClipWeights(from, to [3]float32, u float64) (weights [3]float32) {
	for index := range weights {
		weights[index] = float32(float64(from[index]) + (float64(to[index])-float64(from[index]))*u)
	}
	return weights
}

// insideIconClip reports whether point lies on the inside of the directed edge
// a→b. sign makes either winding of the clip polygon work.
func insideIconClip(a, b, point Point, sign float64) bool {
	cross := (float64(b.X)-float64(a.X))*(float64(point.Y)-float64(a.Y)) -
		(float64(b.Y)-float64(a.Y))*(float64(point.X)-float64(a.X))
	return sign*cross >= -1e-5
}

// iconClipIntersection is where the line from→to crosses the clip edge a→b.
func iconClipIntersection(a, b Point, from, to *iconClipVertex) (Point, float64) {
	ax, ay := float64(a.X), float64(a.Y)
	bx, by := float64(b.X), float64(b.Y)
	fx, fy := float64(from.point.X), float64(from.point.Y)
	tx, ty := float64(to.point.X), float64(to.point.Y)
	dx, dy := tx-fx, ty-fy
	ex, ey := bx-ax, by-ay
	denominator := dx*ey - dy*ex
	if math.Abs(denominator) < 1e-9 {
		return from.point, 0
	}
	u := ((ax-fx)*ey - (ay-fy)*ex) / denominator
	return Point{X: float32(fx + dx*u), Y: float32(fy + dy*u)}, u
}

// emitIconClipTriangles fans a clipped convex polygon. Slivers and duplicate
// corners a cut leaves on the boundary are skipped. It takes the polygon by
// pointer because the fan compacts the shared corner list in place, and a copy
// of the fixed vertex array per clipped triangle is the cost that made a rounded
// clip an order of magnitude slower than the other transforms.
func emitIconClipTriangles(polygon *iconClipPolygon, sourceFlags uint8, emit func([3]Point, uint8, [3][3]float32)) {
	count := 0
	for index := 0; index < polygon.count; index++ {
		next := polygon.vertices[(index+1)%polygon.count]
		if samePoint(polygon.vertices[index].point, next.point) {
			continue
		}
		polygon.vertices[count] = polygon.vertices[index]
		count++
	}
	if count < 3 {
		return
	}
	for index := 1; index+1 < count; index++ {
		a, b, c := polygon.vertices[0], polygon.vertices[index], polygon.vertices[index+1]
		cross := (b.point.X-a.point.X)*(c.point.Y-a.point.Y) - (b.point.Y-a.point.Y)*(c.point.X-a.point.X)
		if !clipFiniteArea(a.point, b.point, c.point) || cross > -1e-5 && cross < 1e-5 {
			continue
		}
		edges := sourceFlags
		if index == 1 && a.boundary {
			edges |= 1
		}
		if b.boundary {
			edges |= 2
		}
		if index+2 == count && polygon.vertices[count-1].boundary {
			edges |= 4
		}
		emit([3]Point{a.point, b.point, c.point}, edges, [3][3]float32{a.weights, b.weights, c.weights})
	}
}

func clipFiniteArea(a, b, c Point) bool {
	for _, point := range [...]Point{a, b, c} {
		if math.IsNaN(float64(point.X)) || math.IsNaN(float64(point.Y)) ||
			math.IsInf(float64(point.X), 0) || math.IsInf(float64(point.Y), 0) {
			return false
		}
	}
	return true
}
