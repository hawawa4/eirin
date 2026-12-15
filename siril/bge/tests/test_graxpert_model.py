"""graxpert_model: finding GraXpert's model, and the image handling around it (with a fake model).
    ./py tests/test_graxpert_model.py
The comparison with GraXpert's own algorithm is tests/plugin/t_plus.py.
"""
import os
import sys
import tempfile

import numpy as np

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from eirinbge import graxpert_model as G


class Siril:
    def __init__(self, conf):
        self.conf = conf

    def get_siril_configdir(self):
        return self.conf


def touch(*parts):
    p = os.path.join(*parts)
    os.makedirs(os.path.dirname(p), exist_ok=True)
    open(p, 'w').close()
    return p


# 1) finding the model
with tempfile.TemporaryDirectory() as d:
    conf, data = os.path.join(d, 'conf'), os.path.join(d, 'data')
    os.makedirs(conf)
    G._gx_data_dir = lambda: data
    siril = Siril(conf)
    assert G.find_model(siril) is None
    path, why = G.available(siril)
    assert path is None and 'GraXpert-AI script' in why
    touch(data, 'bge-ai-models', '1.0.0', 'model.onnx')
    new = touch(data, 'bge-ai-models', '1.0.1', 'model.onnx')
    os.makedirs(os.path.join(data, 'bge-ai-models', '1.0.2'))           # an interrupted download: no model
    assert G.find_model(siril) == new
    chosen = touch(d, 'elsewhere', 'model.onnx')
    cf = os.path.join(conf, 'graxpert_bge_model.conf')
    with open(cf, 'w') as f:
        f.write(chosen + '\n')
    assert G.find_model(siril) == chosen                                  # Siril's choice first
    with open(cf, 'w') as f:
        f.write(os.path.join(d, 'gone.onnx'))
    assert G.find_model(siril) == new                                     # it points nowhere: GraXpert's folder
    assert G.find_model(object()) == new                                  # Siril can't tell its folder


# 2) the image handling, with models that return a known background
class Session:
    out = staticmethod(lambda f: f)

    def __init__(self, path, providers):
        assert providers == ['CPUExecutionProvider']

    def run(self, names, feed):
        f = feed['gen_input_image']
        assert f.shape == (1, 256, 256, 3) and f.dtype == np.float32 and np.abs(f).max() <= 1
        return [self.out(f)]


import onnxruntime  # noqa: E402
onnxruntime.InferenceSession = Session

yy, xx = np.mgrid[:700, :500] / np.array([700, 500]).reshape(2, 1, 1)
tint = np.array([1.0, 0.8, 1.3], np.float32)[:, None, None]
ramp = (0.1 * tint * (1 + 0.5 * yy + 0.3 * xx)).astype(np.float32)
for C in (3, 1):
    out = G.graxpert(ramp[:C], 'model', 0.5)        # this "model" answers: everything is background
    assert out.shape == ramp[:C].shape and out.dtype == np.float32
    flat = np.ptp(out[:, 100:-100, 100:-100]) / np.ptp(ramp[:C])
    print(f'{C} channel(s): ramp left {flat:.4f} of the original')
    assert flat < 0.02                                # flat and, in colour, neutral
Session.out = staticmethod(np.zeros_like)             # background = the median: only an offset per channel
out = G.graxpert(ramp, 'model', 0.5)
assert np.ptp(out - ramp, axis=(1, 2)).max() < 1e-6
const = np.full((3, 300, 300), 0.2, np.float32)       # no spread at all: no division by zero
assert np.abs(G.graxpert(const, 'model', 0.5) - 0.2).max() < 1e-6
print('OK')
