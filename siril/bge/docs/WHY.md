# Why EirinBGE exists

**GraXpert is a great tool.** If your data is reasonably clean (a dark or moderately light-polluted sky, a smooth
gradient, one session), GraXpert is fast and proven, and you probably don't need anything else.

**EirinBGE is for the other kind of data:**
- city skies (Bortle 7–9) and moonlit nights;
- smart-telescope stacks combined from several nights, with brightness steps where the sessions overlap.

On data like that, the gradient is strong, coloured and uneven. GraXpert's AI model then often leaves
coloured bands, and sometimes the result is worse than the input. EirinBGE was built, trained and tuned
specifically for these bad cases.

## Which one to use

| Your data | Use |
|---|---|
| Darker sky, smooth gradient, one session | **GraXpert.** It's excellent at this. |
| Strong, coloured light pollution; GraXpert leaves colour bands or blotches | **EirinBGE** |
| Stacks from several nights / framings, with brightness steps near the edges | **EirinBGE** (it also levels the steps) |
| GraXpert's result looks worse than the original | **EirinBGE** |
| Very large, faint nebulosity (IFN, nebula fields that fill the frame) under a mild gradient | **GraXpert** keeps more of it (see test 3). With a strong gradient, try EirinBGE at a low Strength. |

## Side by side

Each comparison uses the same stack, cropped to the area with data in all corners, linear and processed
with default settings:
- **GraXpert:** Siril's GraXpert-AI script, AI model 1.0.1, subtraction, smoothing 0.5.
- **EirinBGE:** v0.4.0, Strength 67.

**Top row:** Siril's default autostretch. **Bottom row:** a much harder stretch, which shows what is left of the
gradient. All stacks are from a Seestar S30/S50, and none of these objects were used to train EirinBGE.

### NGC 6755: heavy, coloured light pollution
![NGC 6755: original, GraXpert, EirinBGE](img/ngc6755.jpg)

GraXpert removes most of the glow but leaves a red band across the top and coloured streaks along the edges.
EirinBGE leaves a neutral, even Milky Way field.

### NGC 247: extreme light pollution and a faint galaxy
![NGC 247: original, GraXpert, EirinBGE](img/ngc247.jpg)

In the original, the galaxy is almost invisible under the sky glow. GraXpert's result has red, purple and green
bands from top to bottom. EirinBGE's sky is even, and the galaxy shows more structure.

### M16: when background extraction makes it worse
![M16: original, GraXpert, EirinBGE](img/m16.jpg)

This stack combines sessions with different framing, which leaves a dark step across the top, on top of a
strong gradient. By the flatness measure below, GraXpert's result is *less* flat than the input (474 vs 428):
it keeps the step and adds a reddish cast. EirinBGE levels the step, and the Eagle Nebula comes out clearly
stronger.

Low-coverage borders (the right and top strips) stay grainier after any background extraction. That's noise
from fewer subframes, not a gradient. Only cropping removes it (the plugin's *Also trim noisy edges*).

### C63, the Helix Nebula: a strong gradient
![C63: original, GraXpert, EirinBGE](img/c63.jpg)

GraXpert leaves a red corner (top left) and a blue bottom edge. EirinBGE is even.

### M33: a gentler case where GraXpert does well
![M33: original, GraXpert, EirinBGE](img/m33.jpg)

The gradient here is mild, and GraXpert does a good job: its arms even have a bit more contrast. It leaves a
slightly darker ring around the galaxy, where EirinBGE keeps the smooth outer halo. This is the kind of data
where either tool is fine.

## The numbers

### 1. How flat is the result? (12 stacks)
Flatness is the spread of the sky brightness after extraction (5th to 95th percentile of 64-pixel block medians,
in units of the pixel noise). **Lower is flatter.** Removing real objects also lowers it, so test 3 checks that
EirinBGE isn't simply erasing things.

| Stack | Original | GraXpert | EirinBGE |
|---|---|---|---|
| NGC 6755 | 2037 | 323 | **58** |
| NGC 247 | 6982 | 450 | **34** |
| C63 | 3785 | 196 | **33** |
| M27 | 853 | 174 | **41** |
| M74 | 496 | 101 | **26** |
| M16 | 428 | 474 | **98** |
| M45 | 411 | 153 | **47** |
| M66 | 385 | 206 | **29** |
| M86 | 338 | 270 | **35** |
| IC 1284 | 271 | 101 | **57** |
| M33 | 236 | 185 | **117** |
| M46 | 173 | 116 | **24** |

EirinBGE is flatter on all 12 stacks, by a median factor of 4.9. GraXpert made one stack (M16) worse than the
original.

### 2. How accurately is a known gradient removed?
Here a realistic simulated background is added to real stacks: light domes, session-to-session changes,
stacking steps and vignetting. A perfect tool would return the same image with and without it. The score is
the residual difference in units of the noise. **Lower is better.**

| | Average residual | Worst 5% |
|---|---|---|
| GraXpert | 57.1 | 127.1 |
| **EirinBGE** | **13.5** | **28.8** |

### 3. Are real objects kept?
Synthetic galaxies (bulge, disk, spiral arms, dust lanes) and nebulae of known brightness are added to the 12
stacks, and the test measures how much of each object survives. "Faint outskirts" is the part fainter than half
the pixel noise, which is where real data gets lost. **Higher is better.**

| | Galaxies kept | Galaxies, faint outskirts | Nebulae kept | Nebulae, faint outskirts |
|---|---|---|---|---|
| GraXpert | 40% | 19% | 42% | 29% |
| **EirinBGE** | **65%** | **36%** | **48%** | **38%** |

The same test with **large, faint objects** (galaxy disks or nebulae spanning a large part of the frame):

| Large objects | Galaxies kept | Galaxies, faint outskirts | Nebulae kept | Nebulae, faint outskirts |
|---|---|---|---|---|
| GraXpert | 11% | 3% | **45%** | **38%** |
| EirinBGE | **26%** | **9%** | 31% | 22% |

EirinBGE keeps clearly more of a galaxy at both sizes, and slightly more of a normal-sized nebula. **GraXpert
keeps large, faint nebulae better.** The reason is that EirinBGE was tuned to remove strong, uneven gradients,
and a faint nebula that fills the frame looks a lot like one. Neither tool keeps everything: the faint
outskirts of large objects are the hard part for both, and improving EirinBGE there is the current work.

## Limitations
- **Data in all four corners.** EirinBGE is designed for frames with data in all four corners. Crop the empty
  stacking borders first; the plugin can do this for you.
- **Large faint nebulae.** Large, faint nebulosity and the faint outer parts of large objects are still partly
  removed (see test 3); for large faint nebulae GraXpert currently does better. Lower the Strength for targets
  where that matters, or use GraXpert if the gradient is mild.
- **Low-coverage borders** stay noisier than the centre. That's fewer subframes, not a gradient; the plugin's
  *Also trim noisy edges* option crops them off.
- **Tested setups.** EirinBGE was trained and tested mainly on Seestar-type data (one-shot colour, small sensor).
  Other setups should work but haven't been benchmarked.

## How the tests were run
- **Benchmark stacks.** Held out from training by object name.
- **GraXpert baseline.** A re-implementation of Siril's GraXpert-AI script (v2.0.4, AI model 1.0.1, smoothing
  0.5), verified to match it bit for bit; see `baselines/NOTES.md`. GraXpert's own application differs only in
  the size of its smoothing kernel.
- **Scripts.** `bench/showcase.py` (images and flatness), `bench/inject.py` (known gradients) and
  `bench/retain.py` (object retention). Every tool sees exactly the same images, gradients and objects.
