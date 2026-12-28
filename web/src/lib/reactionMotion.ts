export type FlightPoint = { x: number; y: number };
export type FlightTone = 'like' | 'pass';

function cubic(a: FlightPoint, b: FlightPoint, c: FlightPoint, d: FlightPoint, t: number): FlightPoint {
  const u = 1 - t;
  return {
    x: u ** 3 * a.x + 3 * u ** 2 * t * b.x + 3 * u * t ** 2 * c.x + t ** 3 * d.x,
    y: u ** 3 * a.y + 3 * u ** 2 * t * b.y + 3 * u * t ** 2 * c.y + t ** 3 * d.y
  };
}

export function sampleFlight(tone: FlightTone, maxOffset = 1): Keyframe[] {
  const bounce = tone === 'like' ? 0.68 : 0.66;
  const segments: [FlightPoint, FlightPoint, FlightPoint, FlightPoint][] = tone === 'like' ? [
    [{ x: 0, y: 0 }, { x: 18, y: -155 }, { x: 35, y: -254 }, { x: 61, y: -294 }],
    [{ x: 61, y: -294 }, { x: 69, y: -350 }, { x: 82, y: -365 }, { x: 94, y: -392 }]
  ] : [
    [{ x: 0, y: 0 }, { x: 24, y: -120 }, { x: 95, y: -208 }, { x: 150, y: -265 }],
    [{ x: 150, y: -265 }, { x: 162, y: -315 }, { x: 171, y: -335 }, { x: 170, y: -318 }]
  ];
  const frames: Keyframe[] = [
    { transform: 'translate(0px, 0px)', offset: 0 },
    { transform: 'translate(0px, 0px)', offset: 0.22 }
  ];
  segments.forEach((points, index) => {
    const start = index === 0 ? 0.22 : bounce;
    const end = Math.min(index === 0 ? bounce : 1, maxOffset);
    const steps = index === 0 ? 42 : 28;
    if (end <= start) return;
    for (let step = 1; step <= steps; step++) {
      const point = cubic(...points, step / steps);
      frames.push({
        transform: `translate(${point.x.toFixed(2)}px, ${point.y.toFixed(2)}px)`,
        offset: start + (end - start) * (step / steps)
      });
    }
  });
  return frames;
}
