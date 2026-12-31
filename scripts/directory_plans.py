"""Disposable MySQL index-only campaign. No identities, secrets or real payloads."""

import re
import statistics
import time

from directory_capacity import space
from mysql_lifecycle import with_mysql


def plans(sql, size):
    for index, predicate in (
        ("created", ""), ("status", "AND status='disabled'"),
        ("risk", "AND risk=1"), ("mfa", "AND mfa=1"), ("appeal", "AND appeal=1"),
    ):
        cursor = 20000
        name = "users_" + index + "_idx"
        query = f"""SELECT id,directory_payload,session_epoch,status,created_at,risk,appeal,mfa,ban_until
            FROM directory_probe FORCE INDEX ({name}) WHERE app_id=REPEAT('a',36) {predicate}
            AND (created_at<{cursor//100} OR (created_at={cursor//100} AND id<'{cursor:036d}'))
            ORDER BY created_at DESC,id DESC LIMIT 51"""
        timings = []
        for _ in range(7):
            report = sql("EXPLAIN ANALYZE " + query).decode()
            rows = re.findall(r"actual time=[\d.]+\.\.([\d.]+) rows=(\d+) loops=(\d+)", report)
            if (not rows or name not in report or rows[0][1:] != ("51", "1")
                    or any(int(count)*int(loops) > 102 for _, count, loops in rows)
                    or "Sort:" in report):
                raise RuntimeError("unbounded directory plan: " + name)
            timings.append(float(rows[0][0]))
        print(size, name, "last_row_ms median", statistics.median(timings), "max", max(timings), flush=True)


def campaign(env, directory, execute, cid):
    def sql(query):
        return execute(query.encode(), env["AUTHOVA_TEST_DISPOSABLE_DATABASE"])

    print("free before", space(cid, 12), flush=True)
    sql("""CREATE TABLE directory_probe LIKE users;
        CREATE TABLE digits (n INT PRIMARY KEY);
        INSERT INTO digits VALUES (0),(1),(2),(3),(4),(5),(6),(7),(8),(9);
        CREATE TABLE offsets (n INT PRIMARY KEY);
        INSERT INTO offsets SELECT a.n+b.n*10+c.n*100+d.n*1000+e.n*10000
        FROM digits a JOIN digits b JOIN digits c JOIN digits d JOIN digits e WHERE e.n<5""")
    start = time.monotonic()
    for offset in range(0, 10000000, 50000):
        space(cid, 4)
        sql(f"""INSERT INTO directory_probe
            (app_id,id,status,session_epoch,created_at,payload,directory_payload,risk,appeal,mfa)
            SELECT REPEAT('a',36), LPAD(n+{offset},36,'0'), IF(n%10=0,'disabled','active'),
            1,(n+{offset}) DIV 100,X'00',X'00',n%25=0,n%100=0,n%2=0 FROM offsets ORDER BY n""")
        size = offset + 50000
        if size % 1000000 == 0:
            print("inserted", size, "seconds", round(time.monotonic()-start), "free", space(cid, 4), flush=True)
        if size in (1000000, 10000000):
            sql("ANALYZE TABLE directory_probe")
            if int(sql("SELECT COUNT(*) FROM directory_probe")) != size:
                raise RuntimeError("row count mismatch")
            plans(sql, size)


if __name__ == "__main__":
    with_mysql(campaign=campaign, cpus=4)
