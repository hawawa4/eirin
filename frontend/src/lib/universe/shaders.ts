// ── Shared GLSL and uniforms ────────────────────────────────────────────────
// Every layer is drawn with additive blending and no depth test (distances run
// from tens to billions of light years, so depth buffers are no use), so each
// material's fragment shader outputs light to add: colour × strength.

import * as THREE from "three";

/** Uniforms every material shares (the same objects, updated once per frame). */
export interface SharedUniforms {
  [name: string]: THREE.IUniform;
  /** Camera position, world (light years from the Sun). */
  uCam: THREE.IUniform<THREE.Vector3>;
  /** Sky globe radius. */
  uGlobeR: THREE.IUniform<number>;
  /** 1 in the red (night vision) theme: everything turns red. */
  uRed: THREE.IUniform<number>;
  /** Device pixels per CSS pixel. */
  uDpr: THREE.IUniform<number>;
  /** Device pixels per unit of size at distance 1 (for point sizes). */
  uPxPerUnit: THREE.IUniform<number>;
}

export function sharedUniforms(globeR: number): SharedUniforms {
  return {
    uCam: { value: new THREE.Vector3() },
    uGlobeR: { value: globeR },
    uRed: { value: 0 },
    uDpr: { value: 1 },
    uPxPerUnit: { value: 1 },
  };
}

/** Declarations and helpers prepended to every fragment shader. */
export const COMMON = /* glsl */ `
uniform vec3 uCam;
uniform float uGlobeR;
uniform float uRed;
uniform float uDpr;
uniform float uPxPerUnit;

// Brightness of a point on the sky globe as seen from the camera: full on the
// near hemisphere, dimmed to 26% on the far one once the camera is outside
// the globe (inside, all of it is "near").
float facing(vec3 p) {
  float c = length(uCam);
  if (c <= uGlobeR) return 1.0;
  float h = dot(normalize(p), uCam / c) - uGlobeR / c;
  float f = mix(0.26, 1.0, smoothstep(-0.015, 0.015, h));
  return mix(1.0, f, smoothstep(uGlobeR, uGlobeR * 1.3, c));
}

// The red theme keeps the light's brightness and drops its hue.
vec3 themed(vec3 c) {
  float l = dot(c, vec3(0.32, 0.5, 0.18));
  return mix(c, vec3(l * 1.15, l * 0.3, l * 0.2), uRed);
}
`;

/** A ShaderMaterial set up for additive light: no depth, both sides. */
export function lightMaterial(
  shared: SharedUniforms,
  opts: {
    vertexShader: string;
    fragmentShader: string;
    uniforms?: Record<string, THREE.IUniform>;
    side?: THREE.Side;
  },
): THREE.ShaderMaterial {
  return new THREE.ShaderMaterial({
    uniforms: { ...shared, ...opts.uniforms },
    vertexShader: COMMON + opts.vertexShader,
    fragmentShader: COMMON + opts.fragmentShader,
    blending: THREE.AdditiveBlending,
    depthTest: false,
    depthWrite: false,
    transparent: true,
    side: opts.side ?? THREE.DoubleSide,
  });
}

// ── Lines ───────────────────────────────────────────────────────────────────
// One material for every line layer: per-vertex colour, optional dashes
// (aDash ≥ 0 is the running distance along the line, in whatever unit the
// layer picks for uDash), and optional far-side dimming for lines on the globe.

const LINE_VERT = /* glsl */ `
attribute vec3 aColor;
attribute float aDash;
varying vec3 vColor;
varying float vDash;
varying vec3 vWorld;
void main() {
  vColor = aColor;
  vDash = aDash;
  vec4 w = modelMatrix * vec4(position, 1.0);
  vWorld = w.xyz;
  gl_Position = projectionMatrix * viewMatrix * w;
}
`;

const LINE_FRAG = /* glsl */ `
uniform float uOpacity;
uniform float uDash;
uniform float uFacing;
varying vec3 vColor;
varying float vDash;
varying vec3 vWorld;
void main() {
  if (vDash >= 0.0 && fract(vDash / uDash) > 0.55) discard;
  float f = uFacing > 0.5 ? facing(vWorld) : 1.0;
  gl_FragColor = vec4(themed(vColor) * uOpacity * f, 1.0);
}
`;

export interface LineMaterial extends THREE.ShaderMaterial {
  uniforms: SharedUniforms & {
    uOpacity: THREE.IUniform<number>;
    uDash: THREE.IUniform<number>;
    uFacing: THREE.IUniform<number>;
  };
}

export function lineMaterial(shared: SharedUniforms, dash = 1, onGlobe = false): LineMaterial {
  return lightMaterial(shared, {
    vertexShader: LINE_VERT,
    fragmentShader: LINE_FRAG,
    uniforms: {
      uOpacity: { value: 1 },
      uDash: { value: dash },
      uFacing: { value: onGlobe ? 1 : 0 },
    },
  }) as LineMaterial;
}

/** Collects line segments (pairs of points) with colours and dash distances. */
export class SegmentBuilder {
  readonly pos: number[] = [];
  readonly color: number[] = [];
  readonly dash: number[] = [];

  /** A polyline: consecutive points joined; dashDist[i] is point i's running distance (or omit for solid). */
  polyline(
    pts: readonly (readonly number[])[],
    rgb: readonly number[],
    dashDist?: readonly number[],
  ) {
    for (let i = 1; i < pts.length; i++) {
      this.push(pts[i - 1], rgb, dashDist ? dashDist[i - 1] : -1);
      this.push(pts[i], rgb, dashDist ? dashDist[i] : -1);
    }
  }

  push(p: readonly number[], rgb: readonly number[], dash = -1) {
    this.pos.push(p[0], p[1], p[2]);
    this.color.push(rgb[0], rgb[1], rgb[2]);
    this.dash.push(dash);
  }

  geometry(): THREE.BufferGeometry {
    const g = new THREE.BufferGeometry();
    g.setAttribute("position", new THREE.Float32BufferAttribute(this.pos, 3));
    g.setAttribute("aColor", new THREE.Float32BufferAttribute(this.color, 3));
    g.setAttribute("aDash", new THREE.Float32BufferAttribute(this.dash, 1));
    return g;
  }
}

/** A circle of `n` points in the XZ plane (the galactic plane), radius r, centre c. */
export function circleXZ(r: number, n: number, c: readonly number[] = [0, 0, 0]): number[][] {
  const out: number[][] = [];
  for (let i = 0; i <= n; i++) {
    const a = (i / n) * Math.PI * 2;
    out.push([c[0] + r * Math.cos(a), c[1], c[2] + r * Math.sin(a)]);
  }
  return out;
}

// ── Fresnel bubbles ─────────────────────────────────────────────────────────
// A "soap bubble": only the rim of the sphere glows, so it reads as a shell
// without hiding what's inside.

const FRESNEL_VERT = /* glsl */ `
varying vec3 vN;
varying vec3 vWorld;
void main() {
  vec4 w = modelMatrix * vec4(position, 1.0);
  vWorld = w.xyz;
  vN = normalize(mat3(modelMatrix) * normal);
  gl_Position = projectionMatrix * viewMatrix * w;
}
`;

const FRESNEL_FRAG = /* glsl */ `
uniform vec3 uColor;
uniform float uOpacity;
uniform float uPower;
varying vec3 vN;
varying vec3 vWorld;
void main() {
  vec3 v = normalize(uCam - vWorld);
  float rim = pow(1.0 - abs(dot(normalize(vN), v)), uPower);
  gl_FragColor = vec4(themed(uColor) * rim * uOpacity, 1.0);
}
`;

export interface FresnelMaterial extends THREE.ShaderMaterial {
  uniforms: SharedUniforms & {
    uColor: THREE.IUniform<THREE.Color>;
    uOpacity: THREE.IUniform<number>;
    uPower: THREE.IUniform<number>;
  };
}

export function fresnelMaterial(
  shared: SharedUniforms,
  color: THREE.ColorRepresentation,
  power = 3,
): FresnelMaterial {
  return lightMaterial(shared, {
    vertexShader: FRESNEL_VERT,
    fragmentShader: FRESNEL_FRAG,
    uniforms: {
      uColor: { value: new THREE.Color(color) },
      uOpacity: { value: 1 },
      uPower: { value: power },
    },
    side: THREE.FrontSide,
  }) as FresnelMaterial;
}

// ── Points ──────────────────────────────────────────────────────────────────
// A soft Gaussian dot.

export const POINT_SPRITE = /* glsl */ `
float sprite() {
  vec2 d = gl_PointCoord * 2.0 - 1.0;
  float r2 = dot(d, d);
  if (r2 > 1.0) discard;
  return exp(-r2 * 4.0);
}
`;
