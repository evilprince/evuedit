"""Runs a YOLO damage-detection model over images and writes a JSON result file.

Invoked by `evuedit --module evudamage`; not meant to be run by hand.
Usage: damage_infer.py --weights W --conf C --out-dir DIR --result FILE image [image ...]
"""
import argparse
import json
import os
import sys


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
                item["detections"].append(
                    {
                        "class": names[int(box.cls[0])],
                        "confidence": round(float(box.conf[0]), 4),
                        "bbox": [x1, y1, x2, y2],
                    }
                )
            annotated = os.path.join(args.out_dir, "%d.jpg" % index)
            if not cv2.imwrite(annotated, result.plot()):
                raise RuntimeError("could not write annotated image")
            item["annotated"] = annotated
        except Exception as exc:  # report per image so one bad file does not stop a batch
            item["error"] = str(exc)
        output["images"].append(item)

    with open(args.result, "w") as handle:
        json.dump(output, handle)


if __name__ == "__main__":
    sys.exit(main())
