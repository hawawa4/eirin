"""Minimal stand-in for sirilpy, for testing EirinBGE outside Siril."""
import contextlib, os, numpy as np
class LogColor: SALMON = GREEN = RED = DEFAULT = BLUE = 0
class SirilConnectionError(Exception): pass
class CommandError(Exception): pass
class ProcessingThreadBusyError(Exception): pass
class ImageDialogOpenError(Exception): pass
def ensure_installed(*a, **k): return True
class SirilInterface:
    IMG = None; OUT = None; CLI = False; CMDS = []; LOGS = []
    def connect(self): return True
    def is_cli(self): return SirilInterface.CLI
    def is_image_loaded(self): return True
    def cmd(self, *a): SirilInterface.CMDS.append(a)
    @contextlib.contextmanager
    def image_lock(self): yield
    def get_image_pixeldata(self): return SirilInterface.IMG.copy()
    def set_image_pixeldata(self, d): SirilInterface.OUT = d
    def undo_save_state(self, l): pass
    def get_siril_config(self, *a): return False
    def get_siril_configdir(self): return os.path.expanduser("~/.config/siril")
    def get_image_filename(self): return "test.fit"
    def log(self, m, c=None): SirilInterface.LOGS.append(m); print("LOG:", m)
    def update_progress(self, m, f): pass
    def reset_progress(self): pass
    def error_messagebox(self, m): print("ERR:", m)
