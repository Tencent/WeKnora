"""Refresh the CPU retrieval fixture with Xenova/bge-small-zh-v1.5's quantized ONNX export."""
import argparse
import json
import sqlite3
import statistics
import time
from pathlib import Path

import numpy as np
import onnxruntime as ort
import sqlite_vec
from tokenizers import Tokenizer


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("model", type=Path, help="directory containing tokenizer.json and model_quantized.onnx")
    parser.add_argument("--vectors", type=Path, help="also export model outputs for the live retrieval test")
    args = parser.parse_args()
    root = Path(__file__).parent
    documents = [json.loads(line) for line in (root / "pages.jsonl").read_text(encoding="utf-8").splitlines()]
    queries = [json.loads(line) for line in (root / "queries.jsonl").read_text(encoding="utf-8").splitlines()]
    tokenizer = Tokenizer.from_file(str(args.model / "tokenizer.json"))
    options = ort.SessionOptions()
    options.intra_op_num_threads = 2
    session = ort.InferenceSession(str(args.model / "model_quantized.onnx"), options, providers=["CPUExecutionProvider"])

    def encode(text):
        tokens = tokenizer.encode(text)
        inputs = {"input_ids": tokens.ids, "attention_mask": tokens.attention_mask, "token_type_ids": tokens.type_ids}
        data = {item.name: np.asarray([inputs[item.name]], dtype=np.int64) for item in session.get_inputs()}
        cls = session.run(None, data)[0][0, 0]
        return cls / np.linalg.norm(cls)

    vectors = {}
    db = sqlite3.connect(":memory:")
    db.enable_load_extension(True)
    sqlite_vec.load(db)
    db.enable_load_extension(False)
    db.execute("CREATE VIRTUAL TABLE passages USING vec0(embedding float[512] distance_metric=cosine)")
    for i, page in enumerate(documents, start=1):
        text = page["title"] + "\n" + page["text"]
        vector = encode(text)
        vectors[text] = vector.tolist()
        db.execute("INSERT INTO passages(rowid, embedding) VALUES (?, ?)", (i, vector.tobytes()))
    elapsed = []
    for q in queries:
        start = time.perf_counter()
        query = encode("为这个句子生成表示以用于检索相关文章：" + q["query"])
        rows = db.execute(
            "SELECT rowid, distance FROM passages WHERE embedding MATCH ? AND k = ? ORDER BY distance",
            (query.tobytes(), len(documents)),
        ).fetchall()
        elapsed.append((time.perf_counter() - start) * 1000)
        q["hits"] = [documents[i - 1]["id"] for i, distance in rows if 1.0 - distance >= 0.15]
        vectors[q["query"]] = query.tolist()
    db.close()
    if args.vectors:
        args.vectors.write_text(json.dumps(vectors, ensure_ascii=False), encoding="utf-8")
    with (root / "queries.jsonl").open("w", encoding="utf-8", newline="\n") as out:
        for query in queries:
            out.write(json.dumps(query, ensure_ascii=False) + "\n")
    print(f"{len(documents)} documents, {len(queries)} queries, median CPU query embedding + SQLite vector search {statistics.median(elapsed):.2f} ms")


if __name__ == "__main__":
    main()
