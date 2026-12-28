# EirinSharpStar benchmark

Six real Seestar S50/S50 Pro stacks, 1024×1024 centre crops, linear (after SPCC) and the user's
final stretched (PROCESSED) versions. All metrics are measured on the same stars detected in the
original. FWHM ratio < 1 = tighter stars. Flux ratio only for linear data. "dark ring σ" = change
of the deepest point of the radial profile around stars (negative = dark rings introduced),
"bg change σ" = RMS change of star-free background in noise units, "new sources" = strong compact
sources in the output where the original had no signal (hallucinations).

## Linear images (mean over 6 images)

| method | FWHM ratio ↓ | faint ↓ | bright ↓ | flux ratio ≈1 | flux spread ↓ | dark ring σ ≈0 | colour shift ↓ | noise ratio ≈1 | bg change σ ↓ | new sources/Mpx ↓ |
|---|---|---|---|---|---|---|---|---|---|---|
| EirinSharpStar 0.6 | 0.824 | 0.872 | 0.765 | 0.999 | 0.036 | -0.003 | 0.024 | 1.013 | 0.044 | 0.000 |
| EirinSharpStar 1.0 | 0.624 | 0.671 | 0.581 | 1.008 | 0.046 | -0.444 | 0.034 | 1.016 | 0.082 | 0.318 |
| GraXpert s0.5 | 0.740 | 0.724 | 0.807 | 1.056 | 0.205 | -0.029 | 0.207 | 1.001 | 0.071 | 0.159 |
| GraXpert s1.0 | 0.561 | 0.550 | 0.584 | 0.989 | 0.385 | -0.205 | 0.321 | 1.000 | 0.090 | 0.159 |
| CosmicClarity a0.5 | 0.655 | 0.694 | 0.605 | 0.750 | 0.079 | -0.054 | 0.125 | 1.045 | 0.338 | 0.159 |
| CosmicClarity a0.9 | 0.522 | 0.578 | 0.445 | 0.591 | 0.146 | -0.301 | 0.255 | 1.069 | 0.434 | 1.589 |

## Stretched images (mean over 6 images)

| method | FWHM ratio ↓ | faint ↓ | bright ↓ | flux ratio ≈1 | flux spread ↓ | dark ring σ ≈0 | colour shift ↓ | noise ratio ≈1 | bg change σ ↓ | new sources/Mpx ↓ |
|---|---|---|---|---|---|---|---|---|---|---|
| EirinSharpStar 0.6 | 0.882 | 0.885 | 0.874 | – | – | -0.039 | 0.045 | 1.023 | 0.096 | 0.159 |
| EirinSharpStar 1.0 | 0.801 | 0.807 | 0.782 | – | – | -0.108 | 0.084 | 1.023 | 0.134 | 0.954 |
| GraXpert s0.5 | 0.863 | 0.881 | 0.852 | – | – | -0.119 | 0.141 | 1.001 | 0.090 | 0.159 |
| GraXpert s1.0 | 0.746 | 0.777 | 0.738 | – | – | -0.389 | 0.187 | 1.001 | 0.115 | 0.318 |
| CosmicClarity a0.5 | 0.870 | 0.883 | 0.846 | – | – | -0.099 | 0.102 | 1.075 | 0.913 | 1.431 |
| CosmicClarity a0.9 | 0.784 | 0.805 | 0.751 | – | – | -0.560 | 0.234 | 1.124 | 1.499 | 14.941 |

## Visual comparisons

Crops at 3× zoom (linear images auto-stretched identically for display).

### m15_lin

![m15_lin_a](img/m15_lin_a.png)

### m27_str

![m27_str_a](img/m27_str_a.png)
