package app

// SetFilesPublic marks (or unmarks) final images as shown in the public
// gallery. Only marked images ever reach the headless server: the snapshot
// the server loads is pruned to them. The desktop Sky Atlas shows only public
// images too, so it is told to reload (`library:public-changed`): it stays
// mounted for the whole session and would otherwise keep the old set.
func (a *App) SetFilesPublic(paths []string, public bool) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	if a.store() == nil {
		return nil
	}
	if err := a.store().SetFramesPublic(paths, public); err != nil {
		return err
	}
	a.emitEvent("library:public-changed", nil)
	return nil
}
