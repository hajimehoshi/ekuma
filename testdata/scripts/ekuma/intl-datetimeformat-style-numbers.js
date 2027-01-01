// CLDR 49 dateStyle _numbers overrides: hanidec (ja, zh-Hans-{HK,MO,SG} chinese/dangi),
// d=hanidays (zh chinese/dangi), and M=romanlow (haw short).

{
  const d1 = new Date("2025-01-29T12:34:00Z"); // Chinese 2025-01-01
  const d2 = new Date("2025-02-26T12:34:00Z"); // Chinese 2025-01-29

  assert.sameValue(
    new Intl.DateTimeFormat("ja-u-ca-chinese", { dateStyle: "short", timeZone: "UTC" }).format(d2),
    "乙巳-1-29"
  );
  assert.sameValue(
    new Intl.DateTimeFormat("ja-u-ca-chinese", { dateStyle: "medium", timeZone: "UTC" }).format(d1),
    "乙巳年正月一日"
  );
  assert.sameValue(
    new Intl.DateTimeFormat("ja-u-ca-chinese", { dateStyle: "long", timeZone: "UTC" }).format(d2),
    "乙巳年正月二九日"
  );
  assert.sameValue(
    new Intl.DateTimeFormat("ja-u-ca-dangi", { dateStyle: "long", timeZone: "UTC" }).format(d2),
    "乙巳年正月二九日"
  );

  // hanidec applies to date fields, while time fields keep the formatter numbering system.
  assert.sameValue(
    new Intl.DateTimeFormat("ja-u-ca-chinese-nu-arab", {
      dateStyle: "long",
      timeStyle: "short",
      timeZone: "UTC",
    }).format(d2),
    "乙巳年正月二九日 ١٢:٣٤"
  );

  // zh-Hans-{HK,MO,SG} use hanidec; parent zh retains d=hanidays.
  for (const loc of ["zh-Hans-HK-u-ca-chinese", "zh-Hans-MO-u-ca-chinese", "zh-Hans-SG-u-ca-chinese"]) {
    assert.sameValue(
      new Intl.DateTimeFormat(loc, { dateStyle: "long", timeZone: "UTC" }).format(d2),
      "乙巳年正月二九日"
    );
  }
  assert.sameValue(
    new Intl.DateTimeFormat("zh-u-ca-chinese", { dateStyle: "long", timeZone: "UTC" }).format(d2),
    "2025乙巳年正月廿九"
  );
  assert.sameValue(
    new Intl.DateTimeFormat("zh-u-ca-chinese", { dateStyle: "short", timeZone: "UTC" }).format(d2),
    "2025/1/29"
  );

  // haw short uses M=romanlow for months while keeping day/year in the formatter numbering system.
  const romanMonths = ["i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix", "x", "xi", "xii"];
  for (let m = 1; m <= 12; m++) {
    const dm = new Date(Date.UTC(2025, m - 1, 15, 12));
    assert.sameValue(
      new Intl.DateTimeFormat("haw", { dateStyle: "short", timeZone: "UTC" }).format(dm),
      "15/" + romanMonths[m - 1] + "/25"
    );
  }
  assert.sameValue(
    new Intl.DateTimeFormat("haw-u-nu-arab", { dateStyle: "short", timeZone: "UTC" }).format(d2),
    "٢٦/ii/٢٥"
  );
}
