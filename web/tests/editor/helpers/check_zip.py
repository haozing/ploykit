# ZIP 合法性校验（python zipfile 权威实现；node 测试侧调用）
# 用法: python -I check_zip.py <zip路径> <expected.json路径>
# expected.json 形如 { "条目名": "base64字节" } —— 校验：
#   1) ZipFile 打开成功、testzip()（逐条目 CRC 校验）通过；
#   2) 条目名集合与期望一致（含 UTF-8 中文条目名）；
#   3) 每个条目解出字节与期望逐字节一致。
import base64
import json
import sys


def main() -> None:
    zip_path, expected_path = sys.argv[1], sys.argv[2]
    with open(expected_path, "r", encoding="utf-8") as f:
        expected = json.load(f)
    from zipfile import ZipFile

    with ZipFile(zip_path) as zf:
        bad = zf.testzip()
        assert bad is None, f"CRC 校验失败: {bad}"
        names = sorted(zf.namelist())
        exp_names = sorted(expected.keys())
        assert names == exp_names, f"条目名不符:\n zip={names}\n exp={exp_names}"
        for name, b64 in expected.items():
            data = zf.read(name)
            want = base64.b64decode(b64)
            assert data == want, f"字节不一致: {name} (zip {len(data)}B vs exp {len(want)}B)"
    print(f"ZIP_OK entries={len(names)} bytes={sum(len(base64.b64decode(v)) for v in expected.values())}")


main()
