#!/usr/bin/env python3
"""Single-window Mazu inference (matches agent/agent.py perform_detection + warmup).

Reads JSON from stdin:
  {"window_sec":5,"sequences":[[[float]*5]*5],...],"stats_80":[80 floats],"model_dir":"/path"}

Writes one JSON line to stdout: {"verdict":"BENIGN"|"ATTACK"|"SKIP","detail":"..."}

Place mazu_ae_model.pth and benign.npz under model_dir (copy from agent/).
"""
from __future__ import annotations

import json
import os
import sys

import numpy as np
import torch
import torch.nn as nn
from sklearn.preprocessing import StandardScaler
from sklearn.svm import OneClassSVM

LATENT_DIM = 3
MODEL_FILE = "mazu_ae_model.pth"
BENIGN_FILE = "benign.npz"


class MazuMicroAE(nn.Module):
    def __init__(self):
        super().__init__()
        self.encoder = nn.Sequential(
            nn.Conv2d(1, 32, kernel_size=3, padding=1),
            nn.BatchNorm2d(32),
            nn.ReLU(True),
            nn.Conv2d(32, 64, kernel_size=3, padding=0),
            nn.BatchNorm2d(64),
            nn.ReLU(True),
        )
        self.flatten_dim = 64 * 3 * 3
        self.fc_encode = nn.Linear(self.flatten_dim, LATENT_DIM)

    def extract_latent(self, x):
        with torch.no_grad():
            x = self.encoder(x)
            x = x.view(x.size(0), -1)
            latent = self.fc_encode(x)
        return latent


def warmup_detector(ae: MazuMicroAE, device: torch.device, model_dir: str):
    benign_path = os.path.join(model_dir, BENIGN_FILE)
    if not os.path.isfile(benign_path):
        raise FileNotFoundError(f"missing {benign_path}")

    d = np.load(benign_path)
    seq = d["sequences"] if "sequences" in d else d["dft_data"]
    stat = d["stats"] if "stats" in d else d["stat_data"]

    seq = seq.astype(np.float32)
    if seq.max() > 1.0:
        seq /= seq.max() + 1e-6

    batch_size = 256
    latents_list = []
    flat_seq = seq.reshape(-1, 1, 5, 5)
    with torch.no_grad():
        for i in range(0, len(flat_seq), batch_size):
            batch = torch.tensor(flat_seq[i : i + batch_size]).to(device)
            latents_list.append(ae.extract_latent(batch).cpu().numpy())
    feat_seq = np.concatenate(latents_list, axis=0)

    if feat_seq.shape[0] != stat.shape[0]:
        m = min(feat_seq.shape[0], stat.shape[0])
        feat_seq = feat_seq[:m]
        stat = stat[:m]

    feat_fused = np.hstack([feat_seq, stat])
    scaler = StandardScaler()
    scaler.fit(feat_fused)
    clf = OneClassSVM(kernel="rbf", nu=0.01, gamma="scale")
    clf.fit(scaler.transform(feat_fused))
    return scaler, clf


def perform_detection(ae: MazuMicroAE, device: torch.device, scaler: StandardScaler, clf: OneClassSVM, sequences: np.ndarray, stats_80: np.ndarray) -> str:
    if len(sequences) == 0:
        return "SKIP"

    seq_input = sequences.reshape(-1, 1, 5, 5).astype(np.float32)
    if seq_input.max() > 1.0:
        seq_input /= seq_input.max() + 1e-6

    t_input = torch.tensor(seq_input).to(device)
    with torch.no_grad():
        latents = ae.extract_latent(t_input).cpu().numpy()

    latent_window = np.mean(latents, axis=0).reshape(1, -1)
    stats_window = stats_80.reshape(1, -1)
    feat_fused = np.hstack([latent_window, stats_window])

    feat_scaled = scaler.transform(feat_fused)
    pred = clf.predict(feat_scaled)
    return "BENIGN" if pred[0] == 1 else "ATTACK"


def main() -> None:
    raw = sys.stdin.read()
    if not raw.strip():
        print(json.dumps({"verdict": "SKIP", "detail": "empty_stdin"}))
        return

    payload = json.loads(raw)
    model_dir = payload.get("model_dir") or ""
    window_sec = float(payload.get("window_sec") or 5.0)
    seq_list = payload.get("sequences") or []
    stats_80 = np.array(payload.get("stats_80") or [], dtype=np.float64)

    if stats_80.size != 80:
        print(json.dumps({"verdict": "SKIP", "detail": f"stats_80_dim_{stats_80.size}"}))
        return

    model_path = os.path.join(model_dir, MODEL_FILE)
    if not os.path.isfile(model_path):
        print(json.dumps({"verdict": "SKIP", "detail": f"missing_model:{model_path}"}))
        return

    sequences = np.array(seq_list, dtype=np.float32)
    if sequences.size == 0:
        print(json.dumps({"verdict": "SKIP", "detail": "no_sequences"}))
        return

    device = torch.device("cuda" if torch.cuda.is_available() else "cpu")
    ae = MazuMicroAE().to(device)
    ae.load_state_dict(torch.load(model_path, map_location=device), strict=False)
    ae.eval()

    try:
        scaler, clf = warmup_detector(ae, device, model_dir)
    except Exception as e:
        print(json.dumps({"verdict": "SKIP", "detail": f"warmup:{e}"}))
        return

    verdict = perform_detection(ae, device, scaler, clf, sequences, stats_80)
    print(json.dumps({"verdict": verdict, "detail": f"window_sec={window_sec} flows={len(sequences)}"}))


if __name__ == "__main__":
    main()
