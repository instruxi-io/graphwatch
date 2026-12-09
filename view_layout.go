package main

// Switching layouts while watching. The graph, the selection and the stream
// are untouched; only how the same nodes are placed changes.

// watchLayouts is the order tab cycles through.
var watchLayouts = []string{"layers", "mycelium", "waterfall", "tree"}

func nextLayout(cur string) string {
	for i, l := range watchLayouts {
		if l == cur {
			return watchLayouts[(i+1)%len(watchLayouts)]
		}
	}
	return watchLayouts[0]
}

// layoutNow names what the watch view is showing: a pane when one is open,
// otherwise the graph in its current layout.
func layoutNow(v *view, wf *waterfallPane, tr *treePane) string {
	switch {
	case wf.isOpen():
		return "waterfall"
	case tr.isOpen():
		return "tree"
	case v.isMycelium():
		return "mycelium"
	}
	return "layers"
}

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
		v.say("mycelium layout (tab to change)", rgb{90, 210, 170})
	} else {
		v.say("layered layout (tab to change)", rgb{90, 210, 170})
	}
}
