"""Shared by the plugin tests: loads the built script with the sirilpy stand-in, on the CPU.

EIRINBGE_SCRIPT = the built script (default dist/EirinBGE/EirinBGE.py), EIRINBGE_TEST_OUT = where screenshots and the
saved background go (default data_cache/test_out), EIRINBGE_TEST_DATA = the test stacks (default data_cache/realneb).
"""
import importlib.util
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
SCRIPT = os.path.abspath(os.environ.get('EIRINBGE_SCRIPT', os.path.join(ROOT, 'dist', 'EirinBGE', 'EirinBGE.py')))
OUT = os.path.abspath(os.environ.get('EIRINBGE_TEST_OUT', os.path.join(ROOT, 'data_cache', 'test_out')))
DATA = os.path.abspath(os.environ.get('EIRINBGE_TEST_DATA', os.path.join(ROOT, 'data_cache', 'realneb')))
M42 = os.path.join(DATA, 'Stacked_148_M 42_30.0s_LP_20261206-045946.fit')      # uint16, colour
os.makedirs(OUT, exist_ok=True)
sys.path[:0] = [os.path.join(HERE, 'stub'), ROOT]


def load_script(cpu=True):
    """The built script as a module; its Engine only uses the CPU."""
    spec = importlib.util.spec_from_file_location('EB', SCRIPT)
    mod = importlib.util.module_from_spec(spec)
    argv, sys.argv = sys.argv, ['EirinBGE.py']
    try:
        spec.loader.exec_module(mod)
    finally:
        sys.argv = argv
    if cpu:
        engine = mod.Engine
        mod.Engine = lambda use_gpu=True: engine(False)
    return mod
