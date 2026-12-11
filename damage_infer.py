"""Runs a YOLO damage-detection model over images and writes a JSON result file.

Invoked by `evuedit --module evudamage`; not meant to be run by hand.
Usage: damage_infer.py --weights W --conf C --out-dir DIR --result FILE image [image ...]
"""
import argparse
import json
import os
import sys


# BGR colours per damage class (OpenCV uses BGR, not RGB).
COLORS = {
    "dent": (0, 140, 255),          # orange
    "scratch": (0, 220, 255),       # yellow
    "crack": (60, 60, 230),         # red
    "shattered_glass": (230, 160, 0),  # blue
    "broken_lamp": (200, 60, 200),  # magenta
    "flat_tire": (80, 200, 60),     # green
}
DEFAULT_COLOR = (200, 200, 200)


def severity(area_percent):
    """Rough size bucket from how much of the photo the box covers. Not a repair estimate."""
    if area_percent < 2:
        return "small"
    if area_percent < 8:
        return "medium"
    return "large"


def draw(image, detections, cv2):
    """Colour-coded boxes with '#id class conf%' tags, plus a legend strip below the photo."""
    height, width = image.shape[:2]
    scale = max(width, height) / 1000.0
    thick = max(2, int(round(3 * scale)))
    font = cv2.FONT_HERSHEY_SIMPLEX
    fscale = max(0.5, 0.7 * scale)
    ftick = max(1, int(round(1.6 * scale)))
    canvas = image.copy()
    for d in detections:
        color = COLORS.get(d["class"], DEFAULT_COLOR)
        x1, y1, x2, y2 = [int(v) for v in d["bbox"]]
        cv2.rectangle(canvas, (x1, y1), (x2, y2), color, thick)
        text = "#%d %s %d%%" % (d["id"], d["class"].replace("_", " "), round(d["confidence"] * 100))
        (tw, th), base = cv2.getTextSize(text, font, fscale, ftick)
        pad = max(3, int(4 * scale))
        top = y1 - th - base - 2 * pad
        if top < 0:  # no room above the box, put the tag inside it
            top = y1
        left = max(0, min(x1, width - tw - 2 * pad))  # keep the tag inside the photo
        cv2.rectangle(canvas, (left, top), (left + tw + 2 * pad, top + th + base + 2 * pad), color, -1)
        cv2.putText(canvas, text, (left + pad, top + th + pad), font, fscale, (0, 0, 0), ftick, cv2.LINE_AA)

    # Legend strip: total, then one line per class with count.
    counts = {}
    for d in detections:
        counts[d["class"]] = counts.get(d["class"], 0) + 1
    row = int(34 * scale) + 8
    lines = ["%d damage region%s found" % (len(detections), "" if len(detections) == 1 else "s")] if detections else ["No damage detected"]
    strip_h = row * (1 + len(counts)) + row // 2
    strip = canvas[:1, :, :].copy()
    strip = cv2.resize(strip, (width, strip_h))
    strip[:] = (30, 30, 30)
    y = row
    cv2.putText(strip, lines[0], (pad_x := int(16 * scale), y), font, fscale * 1.1, (255, 255, 255), ftick, cv2.LINE_AA)
    for name, n in sorted(counts.items(), key=lambda kv: -kv[1]):
        y += row
        color = COLORS.get(name, DEFAULT_COLOR)
        sw = int(18 * scale)
        cv2.rectangle(strip, (pad_x, y - sw), (pad_x + sw, y), color, -1)
        cv2.putText(strip, "%s x%d" % (name.replace("_", " "), n), (pad_x + sw + 12, y), font, fscale, (255, 255, 255), ftick, cv2.LINE_AA)
    return cv2.vconcat([canvas, strip])


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--weights", required=True)
    parser.add_argument("--conf", type=float, default=0.25)
    parser.add_argument("--out-dir", required=True)
    parser.add_argument("--result", required=True)
    parser.add_argument("files", nargs="+")
    args = parser.parse_args()

    from ultralytics import YOLO
    import cv2

    model = YOLO(args.weights)
    names = model.names
    output = {"model": os.path.basename(args.weights), "images": []}
    for index, path in enumerate(args.files):
        item = {"file": path, "detections": []}
        try:
            result = model.predict(path, conf=args.conf, verbose=False)[0]
            height, width = result.orig_shape
            item["width"], item["height"] = int(width), int(height)
            for box in result.boxes:
                x1, y1, x2, y2 = [round(float(v), 1) for v in box.xyxy[0].tolist()]
                area = round(100.0 * max(0.0, x2 - x1) * max(0.0, y2 - y1) / float(width * height), 2)
                item["detections"].append(
                    {
                        "class": names[int(box.cls[0])],
                        "confidence": round(float(box.conf[0]), 4),
                        "bbox": [x1, y1, x2, y2],
                        "areaPercent": area,
                        "size": severity(area),
                    }
                )
            # Same order as the Go report (highest confidence first) so serial numbers match the JSON.
            item["detections"].sort(key=lambda d: -d["confidence"])
            for number, det in enumerate(item["detections"], 1):
                det["id"] = number
            annotated = os.path.join(args.out_dir, "%d.jpg" % index)
            if not cv2.imwrite(annotated, draw(result.orig_img, item["detections"], cv2)):
                raise RuntimeError("could not write annotated image")
            item["annotated"] = annotated
        except Exception as exc:  # report per image so one bad file does not stop a batch
            item["error"] = str(exc)
        output["images"].append(item)

    with open(args.result, "w") as handle:
        json.dump(output, handle)


if __name__ == "__main__":
    sys.exit(main())
