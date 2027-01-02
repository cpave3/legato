from report import report

assert report(125, 3) == {"net": 375}
assert report(99, 0) == {"net": 0}
