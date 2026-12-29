"""Supported 5.4.0 builds. Each Gen-1 group shares exactly one stock AZ01 image."""
import json
from pathlib import Path
import sys

MODELS = json.loads(Path(__file__).with_name("german-models.json").read_text())
GROUPS = {
    "GEN2": ("PRIME4PLUS", "MIXSTREAMPROGO", "SCLIVE4", "SCLIVE2", "PRIMEGOPLUS", "MIXSTREAMPROPLUS"),
    "AZ04": ("PRIME4G2", "SYSTEMONE"),
    "SC5000": ("SC5000", "SC5000M", "PRIMEGO"),
    "SC6000": ("SC6000", "SC6000M"),
    "PRIME4": ("PRIME4", "PRIME2", "MIXSTREAMPRO"),
}


def group_for(model):
    for group, models in GROUPS.items():
        if model in models:
            return group
    raise ValueError(f"Unknown model: {model}")


def select(model, group):
    if model == "ALL" and group in GROUPS:
        return group, GROUPS[group]
    if group == "single":
        return group_for(model), (model,)
    raise ValueError("Expected one model or ALL with an explicit build group")


def board(model):
    return MODELS[model]["image"].split("-")[-2]


if __name__ == "__main__":
    if sys.argv[1] == "plan":
        family, selected = select(*sys.argv[2:])
        print(family, *selected)
    elif sys.argv[1] == "file":
        model = sys.argv[2]
        print(MODELS[model]["image"], board(model), MODELS[model]["sha256"])
    else:
        raise SystemExit("use plan or file")
