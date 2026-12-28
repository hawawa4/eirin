package app

// SetFilesPublic marks (or unmarks) final images as shown in the public
// gallery, together with the other file of their picture (see GetPictures).
// Only marked images ever reach the headless server: the snapshot the server
// loads is pruned to them. The desktop Sky Atlas shows only public
// images too, so it is told to reload (`library:public-changed`): it stays
// mounted for the whole session and would otherwise keep the old set.
func (a *App) SetFilesPublic(paths []string, public bool) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	if a.store() == nil {
		return nil
	}
	// A picture is public with both its files (processed FITS and export).
	if err := a.store().SetFramesPublic(a.withPartners(paths), public); err != nil {
		return err
	}
	if public {
		a.syncPublicPairs()
	}
	a.emitEvent("library:public-changed", nil)
	return nil
}
