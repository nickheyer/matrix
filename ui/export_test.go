package ui

// GateFileBrowserReadsForTest makes every FileBrowser directory read call gate(dir) first (to
// simulate a slow or hung filesystem) until the returned restore function is called.
func GateFileBrowserReadsForTest(gate func(dir string)) (restore func()) {
	fbReadGate.Store(&gate)
	return func() { fbReadGate.Store(nil) }
}

// ObserveFileBrowserReadsForTest calls landed(dir) each time a FileBrowser directory read has
// stored its listing and requested the re-render it needs, until the returned restore function
// is called.
func ObserveFileBrowserReadsForTest(landed func(dir string)) (restore func()) {
	fbReadLanded.Store(&landed)
	return func() { fbReadLanded.Store(nil) }
}
