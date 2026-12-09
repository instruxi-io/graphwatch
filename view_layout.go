package main

// Switching layouts while watching. The graph, the selection and the stream
// are untouched; only how the same nodes are placed changes.

func (v *view) isMycelium() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.mycelium }

// setMycelium moves between the layered and the radial view. Each layout
// caches its placement, so both caches are dropped and the next frame lays
// the graph out afresh; pan and zoom belong to the layered view and reset.
func (v *view) setMycelium(on bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.mycelium == on {
		return
	}
	v.mycelium = on
	v.myc, v.mycKey = myc{}, [3]int{}
	v.rows = nil
	v.cam = camera{}
	v.gen++
	if on {
		v.say("mycelium layout (m or tab to change)", rgb{90, 210, 170})
	} else {
		v.say("layered layout (m or tab to change)", rgb{90, 210, 170})
	}
}
