import { describe, expect, it } from 'vitest';
import { buildQRCodeSVG, generateQRMatrix } from './qrcode';

describe('qrcode', () => {
  it('generates a valid Version 1 (21x21) matrix with finder patterns for short URLs', () => {
    const matrix = generateQRMatrix('https://a.co/x');
    expect(matrix.length).toBe(21);
    expect(matrix[0].length).toBe(21);
    // Top-left finder pattern center (3,3) and corners (0,0), (0,6), (6,0) must be dark
    expect(matrix[0][0]).toBe(true);
    expect(matrix[3][3]).toBe(true);
    expect(matrix[1][1]).toBe(false);
    // Top-right finder pattern
    expect(matrix[0][20]).toBe(true);
    // Bottom-left finder pattern
    expect(matrix[20][0]).toBe(true);
  });

  it('scales version automatically for longer URLs and builds crisp SVG markup', () => {
    const url = 'https://relay.link/launch-2026?utm_source=newsletter&utm_medium=email&r=qr';
    const matrix = generateQRMatrix(url);
    expect(matrix.length).toBeGreaterThanOrEqual(29);
    const svg = buildQRCodeSVG(url, { fgColor: '#111111', rounded: true });
    expect(svg).toContain('<svg xmlns="http://www.w3.org/2000/svg"');
    expect(svg).toContain('fill="#111111"');
    expect(svg).toContain('rx="0.32"');
  });
});
