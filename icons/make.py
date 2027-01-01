"""Draws the drive icons. Run it here: python make.py"""
import struct
import zlib

DARK, BODY, LIGHT, LED, GREEN = "#1d3247", "#3f6688", "#d5e6f5", "#4cc2ff", "#6fe0a8"

# x, y, width, height, corner radius, colour, on a 64 by 64 square
SHAPES = {
    "server": [(6, 8, 52, 22, 5, BODY), (6, 34, 52, 22, 5, BODY),
               (12, 17, 22, 4, 2, LIGHT), (12, 43, 22, 4, 2, LIGHT),
               (44, 15, 8, 8, 4, GREEN), (44, 41, 8, 8, 4, LED)],
    "board": [(4, 12, 56, 40, 5, "#2f7d62"), (18, 24, 18, 16, 2, DARK),
              (44, 18, 16, 11, 1, LIGHT), (44, 35, 16, 11, 1, LIGHT),
              (10, 16, 4, 4, 2, LED), (18, 16, 4, 4, 2, "#e8c66a"),
              (26, 16, 4, 4, 2, "#e8c66a"), (34, 16, 4, 4, 2, "#e8c66a")],
    "desktop": [(3, 8, 58, 40, 5, DARK), (8, 13, 48, 30, 2, LED),
                (27, 48, 10, 7, 0, BODY), (17, 54, 30, 5, 2, BODY)],
    "laptop": [(10, 10, 44, 34, 4, DARK), (14, 14, 36, 26, 1, LED),
               (2, 46, 60, 8, 4, BODY), (25, 46, 14, 3, 1, LIGHT)],
}


def inside(px, py, x, y, w, h, r):
    if not (x <= px < x + w and y <= py < y + h):
        return False
    dx = max(x + r - px, px - (x + w - r), 0)
    dy = max(y + r - py, py - (y + h - r), 0)
    return dx * dx + dy * dy <= r * r


def png(shapes, size):
    s = 4  # samples across a pixel
    rows = bytearray()
    for j in range(size):
        rows.append(0)
        for i in range(size):
            total, hits = [0, 0, 0], 0
            for b in range(s):
                for a in range(s):
                    px = (i + (a + .5) / s) * 64 / size
                    py = (j + (b + .5) / s) * 64 / size
                    for x, y, w, h, r, c in reversed(shapes):
                        if inside(px, py, x, y, w, h, r):
                            hits += 1
                            for k in range(3):
                                total[k] += int(c[1 + 2 * k:3 + 2 * k], 16)
                            break
            rows += bytes([t // hits if hits else 0 for t in total] + [hits * 255 // (s * s)])

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    head = struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", head) + chunk(b"IDAT", zlib.compress(bytes(rows), 9)) + chunk(b"IEND", b"")


for name, shapes in SHAPES.items():
    sizes = [16, 20, 24, 32, 40, 48, 64, 256]
    images = [png(shapes, n) for n in sizes]
    out = struct.pack("<HHH", 0, 1, len(images))
    at = 6 + 16 * len(images)
    for n, image in zip(sizes, images):
        out += struct.pack("<BBBBHHII", n % 256, n % 256, 0, 0, 1, 32, len(image), at)
        at += len(image)
    with open(name + ".ico", "wb") as f:
        f.write(out + b"".join(images))
