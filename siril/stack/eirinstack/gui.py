"""The EirinStack window (PyQt6, as Siril's own Python scripts use)."""
from __future__ import annotations

import threading
from pathlib import Path
from typing import Callable

from PyQt6.QtCore import QObject, Qt, QThread, pyqtSignal
from PyQt6.QtGui import QTextCharFormat, QTextCursor
from PyQt6.QtWidgets import (
    QCheckBox, QComboBox, QDialog, QDoubleSpinBox, QFileDialog, QFormLayout, QGroupBox, QHBoxLayout,
    QLabel, QLineEdit, QPlainTextEdit, QProgressBar, QPushButton, QSpinBox, QVBoxLayout, QWidget,
)

from . import spcc as spcc_mod
from . import stacker
from .layout import LayoutError, check_lights, describe, format_duration, scan
from .options import Options
from .pipeline import Hooks, Run, RunResult

FRAMING_ITEMS = [
    ("auto", "Auto (mosaic when the pointings spread, else common area)"),
    ("min", "Common area (no ragged edges)"),
    ("max", "Everything any frame covers"),
    ("mosaic", "Mosaic (plate-solved, cropped)"),
]
WEIGHTING_ITEMS = [
    ("noise", "Noise (1/σ², as Siril)"),
    ("wfwhm", "Weighted FWHM"),
    ("nbstars", "Star count"),
    ("none", "None"),
]


class Bridge(QObject):
    """Signals from worker threads to the window."""
    log = pyqtSignal(str, bool)  # text, is_warning
    progress = pyqtSignal(str, float)
    finished = pyqtSignal(object)  # RunResult
    doctor = pyqtSignal(str)


class Worker(QThread):
    def __init__(self, run: Run, after: Callable[[RunResult], None], bridge: Bridge):
        super().__init__()
        self.run_, self.after, self.bridge = run, after, bridge

    def run(self):
        try:
            res = self.run_.run()
        except Exception as e:  # never leave the window stuck in "running"
            res = RunResult(False, f"EirinStack failed: {e!r}")
        try:
            self.after(res)
        except Exception as e:
            self.bridge.log.emit(f"Loading the result failed: {e}", True)
        self.bridge.finished.emit(res)


class Window(QDialog):
    def __init__(self, opts: Options, folder: str, script_dir: Path, siril_userdata: str | None,
                 make_run: Callable[[Path, Options, Path, Hooks], Run],
                 after: Callable[[RunResult, Options], None],
                 save: Callable[[Options], None],
                 siril_hooks: Hooks, version: str):
        super().__init__()
        self.opts, self.script_dir, self.make_run, self.after, self.save = opts, script_dir, make_run, after, save
        self.siril_hooks = siril_hooks
        self.db = spcc_mod.find_database(siril_userdata)
        self.worker: Worker | None = None
        self.run_: Run | None = None
        self.bridge = Bridge()
        self.bridge.log.connect(self._append_log)
        self.bridge.progress.connect(self._set_progress)
        self.bridge.finished.connect(self._finished)
        self.bridge.doctor.connect(lambda s: self.exe_status.setText(s))
        self.setWindowTitle(f"EirinStack {version}")
        self.setMinimumWidth(620)
        self._build(folder)
        self._rescan()
        self._check_exe()

    # ── layout ──────────────────────────────────────────────────────────────
    def _build(self, folder: str):
        o = self.opts
        root = QVBoxLayout(self)
        intro = QLabel("Stacks the lights of a Siril working folder (lights/, darks/, flats/, biases/) "
                       "on the GPU with <b>eirin-stack</b>, Eirin's stacker. Siril makes the master "
                       "frames; eirin-stack calibrates, registers and stacks the lights.")
        intro.setWordWrap(True)
        root.addWidget(intro)

        g = QGroupBox("Folder")
        f = QFormLayout(g)
        self.folder = QLineEdit(folder)
        self.folder.editingFinished.connect(self._rescan)
        f.addRow(self._with_browse(self.folder, self._browse_folder))
        self.found = QLabel()
        self.found.setWordWrap(True)
        f.addRow(self.found)
        root.addWidget(g)

        g = QGroupBox("Stacker")
        f = QFormLayout(g)
        self.exe = QLineEdit(o.exe)
        self.exe.setPlaceholderText("found automatically")
        self.exe.editingFinished.connect(self._check_exe)
        f.addRow("eirin-stack:", self._with_browse(self.exe, self._browse_exe))
        self.exe_status = QLabel()
        self.exe_status.setWordWrap(True)
        f.addRow(self.exe_status)
        root.addWidget(g)

        g = QGroupBox("Stacking")
        f = QFormLayout(g)
        self.framing = self._combo(FRAMING_ITEMS, o.framing)
        f.addRow("Framing:", self.framing)
        self.weighting = self._combo(WEIGHTING_ITEMS, o.weighting)
        f.addRow("Weighting:", self.weighting)
        row = QHBoxLayout()
        self.filter_frames = QCheckBox("Leave out the worst frames: keep the best")
        self.filter_frames.setChecked(o.filter_frames)
        self.keep = QSpinBox()
        self.keep.setRange(50, 100)
        self.keep.setSuffix(" %")
        self.keep.setValue(int(round(min(o.keep_fwhm, o.keep_round, o.keep_bkg))))
        self.keep.setToolTip("By FWHM, roundness and background, each (Eirin's default: 97 %)")
        self.filter_frames.toggled.connect(self.keep.setEnabled)
        self.keep.setEnabled(o.filter_frames)
        row.addWidget(self.filter_frames)
        row.addWidget(self.keep)
        row.addStretch()
        f.addRow(row)
        self.cpu = QCheckBox("Stack on the CPU (no GPU)")
        self.cpu.setChecked(o.cpu)
        f.addRow(self.cpu)
        root.addWidget(g)

        g = QGroupBox("After stacking")
        f = QFormLayout(g)
        row = QHBoxLayout()
        self.bge = QCheckBox("Background extraction (GraXpert's AI model), smoothing")
        self.bge.setChecked(o.bge)
        self.smoothing = QDoubleSpinBox()
        self.smoothing.setRange(0.0, 1.0)
        self.smoothing.setSingleStep(0.05)
        self.smoothing.setValue(o.bge_smoothing)
        self.bge.toggled.connect(self.smoothing.setEnabled)
        self.smoothing.setEnabled(o.bge)
        row.addWidget(self.bge)
        row.addWidget(self.smoothing)
        row.addStretch()
        f.addRow(row)
        self.spcc = QCheckBox("Colour calibration (SPCC, with Gaia spectra)")
        self.spcc.setChecked(bool(o.spcc))
        f.addRow(self.spcc)
        self.sensor = self._name_combo(spcc_mod.sensors(self.db), o.sensor)
        self.filter = self._name_combo(spcc_mod.filters(self.db), o.filter)
        self.sensor_label, self.filter_label = QLabel("Sensor:"), QLabel("Filter:")
        f.addRow(self.sensor_label, self.sensor)
        f.addRow(self.filter_label, self.filter)
        self.spcc.toggled.connect(self._spcc_toggled)
        self._spcc_toggled(self.spcc.isChecked())
        self.load_result = QCheckBox("Load the result in Siril")
        self.load_result.setChecked(o.load_result)
        f.addRow(self.load_result)
        root.addWidget(g)

        self.status = QLabel()
        self.status.setWordWrap(True)
        self.bar = QProgressBar()
        self.bar.setRange(0, 1000)
        self.bar.setTextVisible(False)
        self.log = QPlainTextEdit()
        self.log.setReadOnly(True)
        self.log.setMinimumHeight(140)
        self.log.setMaximumBlockCount(5000)
        for w in (self.bar, self.log):
            w.hide()
        root.addWidget(self.status)
        root.addWidget(self.bar)
        root.addWidget(self.log)

        buttons = QHBoxLayout()
        buttons.addStretch()
        self.go = QPushButton("Stack")
        self.go.setDefault(True)
        self.go.clicked.connect(self._start)
        self.cancel = QPushButton("Cancel")
        self.cancel.clicked.connect(self._cancel)
        self.cancel.hide()
        self.close_btn = QPushButton("Close")
        self.close_btn.clicked.connect(self.close)
        for b in (self.go, self.cancel, self.close_btn):
            buttons.addWidget(b)
        root.addLayout(buttons)
        self.inputs = [w for w in self.findChildren(QWidget) if isinstance(w, (QLineEdit, QComboBox, QCheckBox, QSpinBox, QDoubleSpinBox, QPushButton)) and w not in (self.cancel, self.close_btn)]

    def _with_browse(self, edit: QLineEdit, on_click) -> QWidget:
        w = QWidget()
        lay = QHBoxLayout(w)
        lay.setContentsMargins(0, 0, 0, 0)
        lay.addWidget(edit, 1)
        b = QPushButton("Browse…")
        b.clicked.connect(on_click)
        lay.addWidget(b)
        return w

    @staticmethod
    def _combo(items, current: str) -> QComboBox:
        c = QComboBox()
        for value, label in items:
            c.addItem(label, value)
        i = c.findData(current)
        c.setCurrentIndex(max(0, i))
        return c

    @staticmethod
    def _name_combo(names: list[str], current: str) -> QComboBox:
        c = QComboBox()
        c.setEditable(True)
        c.setInsertPolicy(QComboBox.InsertPolicy.NoInsert)
        c.addItems(names)
        c.setCurrentText(current)
        c.setMinimumContentsLength(28)
        return c

    def _spcc_toggled(self, on: bool):
        for w in (self.sensor, self.filter, self.sensor_label, self.filter_label):
            w.setEnabled(on)

    # ── folder and stacker ──────────────────────────────────────────────────
    def _browse_folder(self):
        d = QFileDialog.getExistingDirectory(self, "Folder with lights/", self.folder.text())
        if d:
            self.folder.setText(d)
            self._rescan()

    def _browse_exe(self):
        p, _ = QFileDialog.getOpenFileName(self, "eirin-stack program", self.exe.text() or str(Path.home()))
        if p:
            self.exe.setText(p)
            self._check_exe()

    def _rescan(self):
        self.lights_ok = False
        lay = scan(self.folder.text().strip() or ".")
        try:
            info = check_lights(lay, every=False)
        except (LayoutError, OSError, ValueError) as e:
            self.found.setText(f"{describe(lay)}<br><span style='color:#e06060'>{e}</span>")
            self._update_go()
            return
        details = [f"{info.width}×{info.height} {info.bayer}"]
        if info.camera:
            details.insert(0, info.camera)
        if info.exposure:
            details.append(f"{info.exposure:g} s subs, {format_duration(info.total_exposure)}")
        self.found.setText(f"{describe(lay)} — {', '.join(details)}")
        sensor, filt = spcc_mod.guess(info.header)
        if sensor:  # a camera we know: its names, and SPCC on unless the user turned it off
            self.sensor.setCurrentText(sensor)
            self.filter.setCurrentText(filt)
            if self.opts.spcc is None:
                self.spcc.setChecked(True)
        self.lights_ok = True
        self._update_go()

    def _check_exe(self):
        self.exe_path = stacker.find(self.exe.text().strip(), self.script_dir)
        if self.exe_path is None:
            self.exe_status.setText(
                "<span style='color:#e06060'>eirin-stack not found.</span> It comes with EirinStack's "
                "release zip (Linux), or is on your PATH with the Eirin app's .deb; or choose the "
                "program above.")
            self._update_go()
            return
        self.exe_status.setText(f"{self.exe_path} — checking…")
        exe = self.exe_path

        def probe():
            ver = stacker.version(exe)
            if not ver:
                self.bridge.doctor.emit(f"<span style='color:#e06060'>{exe} doesn't run.</span>")
                return
            doc = stacker.doctor(exe) or {}
            gpu = doc.get("gpu") or "no GPU found: stacks on the CPU"
            if exe == self.exe_path:
                self.bridge.doctor.emit(f"{ver} — {gpu}<br><small>{exe}</small>")

        threading.Thread(target=probe, daemon=True).start()
        self._update_go()

    def _update_go(self):
        self.go.setEnabled(bool(getattr(self, "lights_ok", False) and getattr(self, "exe_path", None)))

    # ── running ─────────────────────────────────────────────────────────────
    def current_options(self) -> Options:
        o = Options(
            framing=self.framing.currentData(),
            weighting=self.weighting.currentData(),
            filter_frames=self.filter_frames.isChecked(),
            keep_fwhm=float(self.keep.value()),
            keep_round=float(self.keep.value()),
            keep_bkg=float(self.keep.value()),
            keep_stars=self.opts.keep_stars,
            bge=self.bge.isChecked(),
            bge_smoothing=self.smoothing.value(),
            spcc=self.spcc.isChecked(),
            sensor=self.sensor.currentText().strip(),
            filter=self.filter.currentText().strip(),
            whiteref=self.opts.whiteref,
            cpu=self.cpu.isChecked(),
            load_result=self.load_result.isChecked(),
            exe=self.exe.text().strip(),
        )
        return o.normalized()

    def _start(self):
        o = self.current_options()
        self.save(o)
        if o.spcc and not (o.sensor and o.filter):
            self.status.setText("<span style='color:#e06060'>Choose the SPCC sensor and filter, or turn "
                                "colour calibration off.</span>")
            return
        self.log.clear()
        for w in (self.bar, self.log, self.cancel):
            w.show()
        self.go.hide()
        for w in self.inputs:
            w.setEnabled(False)
        self.cancel.setEnabled(True)
        self.bar.setValue(0)

        sh = self.siril_hooks

        def log(msg):
            sh.log(msg)
            self.bridge.log.emit(msg, False)

        def warn(msg):
            sh.warn(msg)
            self.bridge.log.emit(msg, True)

        def progress(label, frac):
            sh.progress(label, frac)
            self.bridge.progress.emit(label, frac)

        self.run_ = self.make_run(Path(self.folder.text().strip()), o, self.exe_path, Hooks(log, warn, progress))
        self.worker = Worker(self.run_, lambda res: self.after(res, o), self.bridge)
        self.worker.start()

    def _cancel(self):
        if self.run_:
            self.cancel.setEnabled(False)
            self.status.setText("Cancelling…")
            self.run_.cancel()

    def _append_log(self, msg: str, warning: bool, color: str = ""):
        color = color or ("#e0a040" if warning else "")
        self.log.moveCursor(QTextCursor.MoveOperation.End)
        if color:
            self.log.appendHtml(f"<span style='color:{color}'>{_html(msg)}</span>")
        else:
            self.log.setCurrentCharFormat(QTextCharFormat())  # don't carry a warning's colour over
            self.log.appendPlainText(msg)
        self.log.moveCursor(QTextCursor.MoveOperation.End)

    def _set_progress(self, label: str, frac: float):
        self.status.setText(label)
        if frac < 0:
            self.bar.setRange(0, 0)  # busy
        else:
            self.bar.setRange(0, 1000)
            self.bar.setValue(int(frac * 1000))

    def _finished(self, res: RunResult):
        self.worker = None
        self.run_ = None
        self.bar.setRange(0, 1000)
        self.bar.setValue(1000 if res.ok else 0)
        color = "#60c060" if res.ok else ("#e0a040" if res.cancelled else "#e06060")
        self.status.setText(f"<span style='color:{color}'>{_html(res.message)}</span>")
        self._append_log(res.message, not res.ok, color)
        self.cancel.hide()
        self.go.show()
        for w in self.inputs:
            w.setEnabled(True)
        self._spcc_toggled(self.spcc.isChecked())
        self.keep.setEnabled(self.filter_frames.isChecked())
        self.smoothing.setEnabled(self.bge.isChecked())
        self._update_go()

    def closeEvent(self, ev):
        if self.run_:
            self.run_.cancel()
            if self.worker:
                self.worker.wait(10000)
        super().closeEvent(ev)

    def keyPressEvent(self, ev):
        # Escape closes a dialog; while stacking, make it cancel instead of leaving a job running.
        if ev.key() == Qt.Key.Key_Escape and self.run_:
            self._cancel()
            return
        super().keyPressEvent(ev)


def _html(s: str) -> str:
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
