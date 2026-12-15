"""A fresh Siril: which AI runtimes the script installs, with PyTorch and / or ONNX Runtime hidden."""
import importlib.util
import os
import tempfile

from harness import load_script
import sirilpy  # the stand-in: harness puts it on the path

installed = []
hidden = set()
find_spec = importlib.util.find_spec
importlib.util.find_spec = lambda name, *a: None if name in hidden else find_spec(name, *a)


def ensure_installed(*mods, **kw):
    installed.extend(mods)
    hidden.difference_update(mods)
    return True


sirilpy.ensure_installed = ensure_installed


def installs(*missing):
    installed.clear()
    hidden.clear()
    hidden.update(missing)
    return load_script(), [m for m in installed if m != 'numpy']


EB, got = installs('torch', 'onnxruntime')
assert got == ['onnxruntime'], got
assert EB.HAVE_ORT
for missing in ((), ('torch',), ('onnxruntime',)):
    EB, got = installs(*missing)
    assert got == [], (missing, got)

# PyTorch only: ONNX Runtime is installed when GraXpert's model is there to be run, and only then
siril = sirilpy.SirilInterface()
with tempfile.TemporaryDirectory() as d:
    siril.get_siril_configdir = lambda: d
    EB._gx_data_dir = lambda: d
    EB.prepare_graxpert(siril)
    assert 'onnxruntime' not in installed
    assert EB.available(siril)[0] is None
    open(os.path.join(d, 'model.onnx'), 'w').close()
    with open(os.path.join(d, 'graxpert_bge_model.conf'), 'w') as f:
        f.write(os.path.join(d, 'model.onnx') + '\n')
    EB.prepare_graxpert(siril)
    assert installed[-1] == 'onnxruntime', installed
print('OK')
