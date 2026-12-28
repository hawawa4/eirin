"""Selection rule for the plugin's LARGE-NEBULA option (night 3): every (checkpoint, smoothing variant) scored by
bench/nebmode.py, against GraXpert.

  score = mean of: Witch Head deep (interior structure kept vs GraXpert), Witch Head single night (same), Merope
          (M45 nebula retention vs GraXpert), mean interior structure of the other real nebulae. Each capped at 1.2.
  rails (the option must stay cleaner than GraXpert, measured on the same subsets, see --ref):
          gradient-injection rms <= GraXpert's; flatness, border flatness and NGC 6755 blotch <= half of GraXpert's.
A challenger wins if it passes the rails and beats the champion's score by --margin.
    ./py tools/neb_select.py --summaries CKPT=DIR/summary.json ... --champion 'CKPT|VARIANT' [--init] --tag n1
Prints 'WINNER <ckpt> <variant> <score>' (the champion again if nobody won) and appends a table to --out.
--init: no champion yet; the best passing entry wins (used for the starting point).
"""
import argparse, json, os
import numpy as np

OTHERS_EXCL = ('NGC1909deep', 'NGC1909')


def score(v):
    c = lambda t: min(float(t), 1.2)
    others = [c(x) for k, x in v.items() if k.startswith('RI_') and k[3:] not in OTHERS_EXCL + ('witch_deep', 'mean')]
    parts = dict(deep=c(v.get('RI_NGC1909deep', np.nan)), single=c(v.get('RI_NGC1909', np.nan)),
                 merope=c(v.get('merope', np.nan)), others=float(np.mean(others)) if others else np.nan)
    return float(np.nanmean(list(parts.values()))), parts


def rails(v, ref):
    fails = []
    if v.get('inj_rms', 0) > ref['inj_rms']: fails.append(f"inject {v['inj_rms']:.0f} > {ref['inj_rms']:.0f}")
    if v.get('flat', 0) > ref['flat'] / 2: fails.append(f"flat {v['flat']:.0f} > {ref['flat'] / 2:.0f}")
    if v.get('border', 0) > ref['border'] / 2: fails.append(f"border {v['border']:.0f} > {ref['border'] / 2:.0f}")
    if v.get('blotch', 0) > ref['blotch'] / 2: fails.append(f"blotch {v['blotch']:.1f} > {ref['blotch'] / 2:.1f}")
    return fails


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--summaries', nargs='+', required=True); ap.add_argument('--champion', default='')
    ap.add_argument('--init', action='store_true'); ap.add_argument('--tag', default='')
    ap.add_argument('--ref', default='data_cache/logs/n3/gx_nebref.log'); ap.add_argument('--margin', type=float, default=0.03)
    ap.add_argument('--out', default='docs/OVERNIGHT_RESULTS_night3.md')
    a = ap.parse_args()
    ref = json.loads(open(a.ref).read().strip().splitlines()[-1])
    rows = []
    for s in a.summaries:
        ck, path = s.split('=', 1)
        for var, v in json.load(open(path)).items():
            sc, parts = score(v)
            rows.append(dict(ck=ck, var=var, sc=sc, parts=parts, v=v, fails=rails(v, ref)))
    champ = None
    if a.champion:
        cck, cvar = a.champion.split('|')
        champ = next((r for r in rows if r['ck'] == cck and r['var'] == cvar), None)
    ok = [r for r in rows if not r['fails'] and not np.isnan(r['sc'])]
    best = max(ok, key=lambda r: r['sc']) if ok else None
    if a.init or champ is None:
        win = best or champ
        why = 'starting point: best entry that passes the rails'
    elif best is not None and best['sc'] >= champ['sc'] + a.margin and (best['ck'], best['var']) != (champ['ck'], champ['var']):
        win, why = best, f"beats the champion's {champ['sc']:.3f} by >= {a.margin}"
    else:
        win, why = champ, 'no entry passed the rails and beat the champion by the margin'
    md = [f"\n## {a.tag or 'round'}: {why}\n",
          f"GraXpert reference (same subsets): inject {ref['inj_rms']:.0f}, flat {ref['flat']:.0f}, border {ref['border']:.0f}, blotch {ref['blotch']:.1f}.\n",
          '| checkpoint | variant | score | Witch Head deep | Witch Head single | Merope | other nebulae | inject rms | flat | border | blotch | rails |',
          '|---|---|---|---|---|---|---|---|---|---|---|---|']
    for r in sorted(rows, key=lambda r: -r['sc']):
        p, v = r['parts'], r['v']
        mark = ' **(winner)**' if win is r else (' (champion)' if champ is r else '')
        md.append(f"| `{r['ck']}`{mark} | {r['var']} | {r['sc']:.3f} | {p['deep']:.2f} | {p['single']:.2f} | {p['merope']:.2f} | "
                  f"{p['others']:.2f} | {v.get('inj_rms', np.nan):.0f} | {v.get('flat', np.nan):.0f} | {v.get('border', np.nan):.0f} | "
                  f"{v.get('blotch', np.nan):.1f} | {'; '.join(r['fails']) or 'ok'} |")
    if a.out:
        new = not os.path.exists(a.out)
        with open(a.out, 'a') as f:
            if new:
                f.write('# Overnight results, night 3: the large-nebula option\n\nSelection rule: `tools/neb_select.py`. '
                        'Structure numbers are relative to GraXpert (1 = keeps as much); interior only, 15% border excluded.\n')
            f.write('\n'.join(md) + '\n')
    print('\n'.join(md))
    if win is not None:
        print(f"WINNER {win['ck']} {win['var']} {win['sc']:.3f}")


if __name__ == '__main__':
    main()
