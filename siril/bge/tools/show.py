"""./py tools/show.py out.png file.fit [maxdim] [linked]"""
import sys, os
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from eirinbge.io import load, to_png
x, _ = load(sys.argv[2])
to_png(sys.argv[1], x, int(sys.argv[3]) if len(sys.argv) > 3 else 1200, linked=len(sys.argv) > 4)
