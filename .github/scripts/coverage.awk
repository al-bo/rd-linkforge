# Go profiles contain one row per block: location, statement count, execution count.
function report(dir, minimum,    passed) {
  passed = total[dir] > 0 && covered[dir] * 100 >= minimum * total[dir]
  if (!passed) failed = 1
  printf "| `%s/` | %d / %d | %s | %d%% | %s |\n", dir, covered[dir], total[dir], \
    total[dir] ? sprintf("%.2f%%", 100 * covered[dir] / total[dir]) : "No data", \
    minimum, passed ? "Pass" : "Fail"
}

$1 == "mode:" { next }
{
  if (FILENAME == ARGV[1] && index($1, module "/internal/") == 1) dir = "internal"
  else if (FILENAME == ARGV[2] && index($1, module "/pkg/") == 1) dir = "pkg"
  else next

  total[dir] += $2
  if ($3 > 0) covered[dir] += $2
}

END {
  print "## Go test coverage\n"
  print "| Directory | Statements covered | Coverage | Minimum | Result |"
  print "| --- | ---: | ---: | ---: | --- |"
  report("internal", 75)
  report("pkg", 90)
  exit failed
}
