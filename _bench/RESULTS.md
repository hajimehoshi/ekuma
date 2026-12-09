# Engine comparison results

The results of the [engine comparison](README.md) for each benchmark. The summary in
[Results](README.md#results) gives the date and the machine of the measurement, and
[Method](README.md#method) explains how the times are measured and compared. The raw
outputs are [v8.txt](results/darwin_arm64/v8.txt) and
[micro.txt](results/darwin_arm64/micro.txt).

## V8 benchmark suite v7

Time relative to Ekuma's:

<!-- BEGIN jsbench V8.relative -->

```
                                                           go-quickjs     go-quickjs  modernc.org/                  QuickJS                   v8go           v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   (interpreter)  (JIT)       quickjs       BeastJS  QJS    (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      1.00    8.85   7.09  1.25    7.18     55.9   1.14           0.205        3.72         1.13      5.79  1.76     6.30             1.50           0.0528
DeltaBlue     1.00    7.96   8.55  1.69    7.76     64.0   1.25           0.191        4.83         1.59      6.86  2.15     7.16             1.53           0.0182
Encrypt       1.00   18.0   13.2   1.62    7.16     59.6   0.937          0.210        3.52         1.20       n/a  2.14     6.74             1.84           0.0434
Decrypt       1.00   10.5   10.3   1.28    4.77     47.1   0.737          0.178        2.94         0.940      n/a  1.57     4.36             1.37           0.0340
RayTrace      1.00   15.9   17.2   1.76   12.0      52.7   1.21           0.389        5.55         1.89     13.3   2.39     7.14             1.29           0.0693
Earley        1.00    7.29   6.48  0.942   4.26     62.1   1.27           0.591        2.91         1.18       n/a  1.52     2.73             0.594          0.0461
Boyer         1.00    9.91  11.6   1.37    6.80     56.4   0.950          0.468        3.75         1.01       n/a  1.82     4.72             0.989          0.0694
RegExp        1.00   13.6   14.4   1.54    7.93       n/a  0.920          0.669       11.0          1.53     34.9   8.75     7.84             0.733          0.318
Splay         1.00    7.79   6.69  1.06    4.12     30.8   1.01           0.701        2.54         0.873     5.19  1.29     4.43             0.868          0.150
NavierStokes  1.00   20.6   23.0   1.93    8.40     92.4   1.10           0.270        4.97         1.38     13.2   2.42     9.35             2.62           0.161
Geomean       1.00   11.3   10.9   1.41    6.69     55.8   1.04           0.339        4.16         1.24     10.4   2.17     5.75             1.22           0.0689
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja    Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.31    11.6     9.30    1.63     9.41      73.3     1.50           0.269        4.88         1.49      7.60     2.31     8.26            1.97           0.0692
DeltaBlue     ms      1.93    15.4    16.5     3.25    15.0      123       2.40           0.369        9.32         3.06     13.2      4.14    13.8             2.96           0.0351
Encrypt       ms      1.82    32.7    24.1     2.95    13.0      109       1.71           0.383        6.41         2.19       n/a     3.90    12.3             3.35           0.0791
Decrypt       ms     44.5    468     460      56.8    212       2096      32.8            7.91       131           41.8        n/a    69.7    194              60.8            1.51
RayTrace      ms      8.50   135     146      15.0    102        448      10.3            3.31        47.2         16.1     113       20.4     60.7            11.0            0.589
Earley        ms      2.56    18.7    16.6     2.42    10.9      159       3.25           1.52         7.46         3.02       n/a     3.89     7.00            1.52           0.118
Boyer         ms     30.8    305     358      42.1    209       1736      29.2           14.4        115           31.1        n/a    56.0    145              30.4            2.13
RegExp        ms     16.0    216     229      24.5    127           n/a   14.7           10.7        175           24.4     558      140      125              11.7            5.07
Splay         µs    811     6315    5422     862     3343      24967     817            569         2059          708      4205     1042     3594             704            121
NavierStokes  ms     18.1    372     414      34.8    152       1668      19.9            4.87        89.8         25.0     238       43.7    169              47.4            2.91
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     16.9     17.0    1.89     8.71    n/a    0.522         0.592        5.85         0.988      8.67   1.76    11.7             2.55           0.240
empty_down_loop         1.00     15.6     16.1    1.80     9.41    n/a    1.07          0.987        6.32         0.891      7.64   1.58     9.84            1.90           0.210
empty_down_loop2        1.00     19.3     20.2    2.03    12.3     n/a    1.99          0.588        6.56         1.50      13.7    2.34    10.8             2.66           0.226
empty_do_loop           1.00     18.2     18.9    2.14    10.9     n/a    0.548         0.729        6.65         0.977      8.53   2.28     6.91            1.97           0.219
date_now                1.00      3.59     3.14   0.943    3.12    n/a    1.43          1.02         2.34         1.08       4.52   0.655    4.70            1.38           0.708
date_parse              1.00      2.48     2.56   1.65      n/a    n/a    2.21          2.10         5.85         1.15       6.27   2.16     2.45            2.85           2.66
prop_read               1.00     16.6     16.3    1.54    10.9     n/a    0.777         0.259        5.28         0.969      9.98   2.22     9.51            1.65           0.0971
prop_write              1.00     18.2     29.2    1.35    12.7     n/a    0.786         0.259        6.08         1.11      12.1    2.11    13.6             2.08           0.0684
prop_update             1.00     19.1     20.0    2.02    12.7     n/a    0.481         0.116        6.46         1.37      15.2    1.95    15.7             3.10           0.122
prop_create             1.00     10.1     10.1    2.06    11.4     n/a    1.72          2.01         4.26         1.35      10.2    2.06     3.82            1.06           0.351
prop_clone              1.00     26.4     26.2    1.40    10.7     n/a    0.744         0.780        9.82         2.66      15.7    5.40    35.7             0.189          0.145
prop_delete             1.00      9.54     9.46   1.93    12.7     n/a    1.13          1.55         3.86         1.49       6.24   1.95    14.0             0.860          0.691
array_read              1.00     14.9     14.4    2.02     8.93    n/a    0.881         0.288        5.54         0.958     10.7    2.28    11.6             2.61           0.172
array_write             1.00     27.0     24.0    2.03    10.0     n/a    0.617         0.312        4.96         0.951     33.4    1.52    15.1             3.01           0.0665
array_update            1.00     19.8     39.8    4.36    20.4     n/a    0.549         0.407        6.57         2.17      20.4    2.11    20.0             4.66           0.105
array_prop_create       1.00     15.2     17.3    3.22     6.28    n/a    1.06          0.770        3.29         1.07      11.4    1.49     6.67            1.70           0.395
array_slice             1.00     46.2     69.6    4.48    20.7     n/a    4.14          3.94        30.6          1.57      34.7   13.0      1.51            0.146          0.159
array_length_read       1.00     15.5     15.6    1.55     8.88    n/a    0.795         0.249        5.99         0.988      9.76   2.25     9.97            1.73           0.266
array_length_decr       1.00     15.7     15.7    8.06     8.22    n/a    0.991         0.818        8.09         1.93      11.4    2.84     9.74            3.49           2.43
array_hole_length_decr  1.00      7.89     8.08   3.69     6.48    n/a    0.456         0.372        5.59         2.97       9.40   2.85     4.12            1.57           1.11
array_push              1.00     11.6     11.8    1.64     9.33    n/a    1.11          0.404        5.02         0.877     14.5    1.51     7.15            0.941          0.116
array_pop               1.00     12.1     12.1    4.59    13.1     n/a    1.50          0.473       11.1          2.34      10.7    3.23     9.93            1.33           0.206
typed_array_read        1.00      7.17     7.29   1.47     4.99    n/a    0.708         0.129        2.70         1.06       4.95   1.10     6.21            1.41           0.101
typed_array_write       1.00     17.7     16.7    4.24    20.5     n/a    1.09          0.401        6.05         2.02      25.3    2.26    15.7             3.07           0.0548
arguments_read          1.00     23.8     24.1    1.38    13.7     n/a    1.16          0.119        5.58         0.885       n/a   1.88     7.56            1.40           0.171
arguments_strict_read   1.00     23.2     26.6    1.95    14.8     n/a    2.05          0.158        4.02         0.869       n/a   1.68     7.88            1.35           0.172
global_read             1.00     15.1     15.4    1.69     7.32    n/a    0.982         0.295        4.53         0.900      9.88   2.50    11.1             1.55           0.0640
global_write            1.00     37.5     34.7    2.29    18.3     n/a    0.972         0.854        6.97         0.959     19.8    2.02    18.2             2.20           0.116
global_write_strict     1.00     43.0     43.1    2.28    17.9     n/a    1.04          1.02         7.45         0.932     20.4    2.10    18.8             2.19           0.117
local_destruct          1.00     15.0     10.5    1.52    26.2     n/a    1.31          1.05         6.75         1.53      47.5    2.28    48.4             2.93           0.0817
global_destruct         1.00     15.9     11.1    1.05    19.3     n/a    1.14          0.942        4.84         1.12      12.2    1.51    35.1             1.77           0.114
global_destruct_strict  1.00     11.1     11.1    0.990   28.1     n/a    0.971         0.905        4.65         1.09      11.1    1.46    35.6             1.84           0.118
global_func_call        1.00      9.10     9.55   2.12     7.30    n/a    0.520         0.0900       5.20         0.814      6.73   1.70     7.62            2.12           0.0162
func_call               1.00      9.84    10.1    2.48     9.15    n/a    0.578         0.905        7.97         1.08       7.22   2.26     8.75            2.70           0.0201
func_closure_call       1.00     13.5     12.1    3.41    12.8     n/a    3.75          1.27         7.93         1.32       8.79   2.81    11.7             3.29           0.450
int_arith               1.00     18.2     18.1    1.79     8.03    n/a    0.816         0.360        6.67         0.980     11.4    2.14     9.62            2.11           0.0775
float_arith             1.00     19.0     19.4    1.39     6.20    n/a    0.543         0.191        4.11         0.821      8.63   1.66     7.58            2.35           0.0989
map_set_string          1.00      4.65     3.79   0.886    4.60    n/a    1.07          0.883        3.44         1.25       4.33   1.17     4.13            0.481          0.193
map_set_int             1.00      4.16     4.06   1.14     6.53    n/a    1.25          1.06         3.46         1.04      73.3    1.21     4.81            0.883          0.212
map_set_bigint          1.00      4.21     4.24   1.50      n/a    n/a    1.08          0.733        3.20         0.897     93.3    0.906    5.09            1.12           0.781
map_delete              1.00      2.84     2.69   0.629    4.23    n/a    0.823         0.669        2.35         0.950       n/a   0.888    3.72            0.410          0.135
weak_map_set            1.00   2421     1858     35.3      3.02    n/a    1.06          1.52         2.23         0.913       n/a   0.708    3.56            0.664          0.317
weak_map_delete         1.00     39.3     32.0    1.11     4.59    n/a    1.60          1.49         2.53         0.730       n/a   0.882    4.29            0.690          0.293
array_for               1.00     13.5     13.4    1.56     7.65    n/a    0.817         0.278        5.29         0.857      9.37   2.04     9.98            2.30           0.191
array_for_in            1.00     17.2     17.6    2.40     7.10    n/a    0.565         0.513        5.82         1.89       8.84   2.42     4.57            0.998          0.830
array_for_of            1.00      7.81     7.69   1.06     6.70    n/a    0.492         0.351        5.39         1.05       6.39   1.74    68.2             2.96           0.360
math_min                1.00      7.97     7.81   1.76     5.53    n/a    0.993         0.106        4.97         1.17       6.17   1.17     9.35            2.04           0.0649
regexp_ascii            1.00      8.66     8.82   1.74     4.38    n/a    1.07          1.04         2.63         1.43      10.3    1.08     3.93            0.417          0.279
regexp_utf16            1.00      7.02    14.6    1.54     2.96    n/a    0.906         0.924        1.84         1.20       9.15   1.40     5.46            0.341          0.212
regexp_replace          1.00      7.08     7.32   2.29     4.63    n/a    1.29          1.02         3.57         1.98      39.1    4.69    14.5             0.601          0.484
string_length           1.00     26.0     23.1    1.18     6.88    n/a    0.560         0.177        5.04         0.632      7.00   1.69     9.15            1.83           1.37
string_build1           1.00     11.2     11.2    4.33    19.4     n/a    2.05          1.95         4.47         1.37      15.6    1.74     7.06            1.53           0.325
string_build1x          1.00     12.4     14.1    5.41    66.8     n/a   11.1           2.36         5.68         1.49      16.7    1.83     7.34            1.60           0.338
string_build2c          1.00     15.9     13.8    3.87    30.3     n/a    1.46          1.48         3.77         1.13      13.4    1.57     5.65            1.14           0.238
string_build2           1.00     11.3     11.4    4.54    19.0     n/a    3.98          2.20         9.63         1.80      18.2    5.72     7.41            1.59           0.343
string_build3           1.00     24.2     17.5    4.62    36.1     n/a    3.67          3.58         7.91         3.76      15.8    3.63    10.0             1.85           0.323
string_build4           1.00      2.80     2.83   1.11     4.72    n/a    0.949         0.608        2.27         1.26       4.54   1.35     1.92            0.376          0.0772
string_build_large1     1.00     10.9      9.87   3.35   828       n/a    1.71          2.05         8.98         1.25     162      4.33     6.22            1.36           0.886
string_build_large2     1.00     10.4     10.9    2.62   764       n/a    3.08          2.79         7.87         4.63     150      4.16     7.38            1.38           0.994
string_concat           1.00     10.5      7.53   7.28     8.01    n/a    7.44          7.15         4.22         2.15      14.1    2.62    15.5             0.820          0.895
string_array_join       1.00      6.13     5.51   1.95     2.52    n/a    3.42          5.05         3.23         1.23       6.54   2.23     1.87            0.872          0.817
string_template         1.00      5.93     5.99  12.0     13.6     n/a    3.40          4.81         6.80         2.72      25.1    3.26     8.83            2.33           1.08
int_to_string           1.00      5.93     5.98   2.16     5.84    n/a    2.23          1.60         4.61         1.77       7.52   1.67     3.16            1.06           0.277
int_toString            1.00      6.52     6.50   2.05     5.13    n/a    1.53          1.15         5.34         1.32       6.79   1.53     6.60            0.864          0.304
float_to_string         1.00      3.52     3.49   1.89     1.86    n/a    1.42          1.27         6.52         1.16       7.21   3.16     3.08            1.00           0.666
float_toString          1.00      3.14     3.11   2.22     2.22    n/a    1.21          0.961        5.55         1.01       6.93   2.81     4.35            0.990          0.668
float_toFixed           1.00      8.13     7.74   2.07     2.16    n/a    1.00          0.852        2.54         1.01       3.44   0.995    3.35            1.23           1.01
float_toPrecision       1.00      2.39     2.29   6.06     2.32    n/a    0.829         0.644        2.06         0.889      2.87   0.858    2.70            0.700          0.496
float_toExponential     1.00      2.74     2.59   6.82     2.65    n/a    0.988         0.811        2.44         1.04       3.31   1.01     3.10            0.784          0.545
string_to_int           1.00     11.2     12.2    5.15     5.57    n/a    1.48          0.133       11.9          4.97      16.3    6.38     6.28            1.46           0.365
string_to_float         1.00     10.8     13.5    4.38     6.14    n/a    2.57          0.304       13.5          8.00      15.3    7.60     7.25            2.80           1.80
bigint32_arith          1.00     24.7     25.8   15.3     25.0     n/a    0.913         0.192       10.3          5.01      17.6    2.36    12.9             2.65           0.435
bigint64_arith          1.00     10.3     10.6    6.05     9.70    n/a    0.397         0.0889       4.69         2.40       9.38   1.39     5.60            1.25           1.14
bigint256_arith         1.00      3.80     3.78   2.35     3.63    n/a    1.44          1.08         2.91         1.94       5.51   1.15     3.49            0.682          0.420
Geomean                 1.00     11.8     11.9    2.42     9.62    n/a    1.20          0.684        5.10         1.36      12.0    1.99     7.74            1.37           0.267
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.32      39.2       39.4      4.38      20.2   n/a      1.21           1.37        13.6          2.29     20.1       4.07     27.1             5.91          0.557
empty_down_loop         ns      2.57      40.2       41.4      4.62      24.2   n/a      2.76           2.54        16.3          2.29     19.7       4.07     25.3             4.90          0.541
empty_down_loop2        ns      2.39      46.1       48.2      4.84      29.3   n/a      4.75           1.41        15.7          3.58     32.6       5.58     25.8             6.35          0.540
empty_do_loop           ns      2.44      44.4       46.0      5.21      26.4   n/a      1.33           1.77        16.2          2.38     20.8       5.55     16.8             4.80          0.533
date_now                ns     37.0      133        116       34.9      116     n/a     52.8           37.9         86.5         40.0     167        24.2     174              51.0          26.2
date_parse              µs      1.35       3.36       3.46     2.23        n/a  n/a      3.00           2.84         7.93         1.55      8.50      2.92      3.32            3.87          3.60
prop_read               ns     12.1      201        197       18.7      132     n/a      9.43           3.14        64.0         11.8     121        26.9     115              20.0           1.18
prop_write              ns      7.76     141        227       10.5       98.7   n/a      6.10           2.01        47.2          8.63     93.7      16.4     106              16.2           0.531
prop_update             ns     14.1      269        282       28.5      180     n/a      6.79           1.64        91.2         19.3     215        27.5     221              43.8           1.72
prop_create             ns    272       2762       2744      561       3104     n/a    468            547         1162          368      2776       562      1041             289            95.7
prop_clone              ns    140       3697       3671      196       1493     n/a    104            109         1374          373      2198       756      4988              26.5          20.3
prop_delete             ns    570       5444       5395     1103       7241     n/a    643            884         2203          848      3561      1113      7989             490           394
array_read              ns     27.3      407        394       55.2      244     n/a     24.0            7.85       151           26.1     292        62.2     316              71.3           4.71
array_write             ns     22.9      618        550       46.3      229     n/a     14.1            7.13       114           21.8     763        34.8     346              68.9           1.52
array_update            ns     30.8      610       1224      134        627     n/a     16.9           12.5        202           66.6     628        65.1     616             143             3.22
array_prop_create       µs      7.83     119        136       25.2       49.2   n/a      8.30           6.04        25.8          8.37     89.4      11.7      52.3            13.3           3.10
array_slice             ns    774      35774      53890     3466      16004     n/a   3206           3052        23687         1217     26856     10068      1170             113           123
array_length_read       ns     11.6      179        181       17.9      103     n/a      9.20           2.88        69.2         11.4     113        26.1     115              20.1           3.08
array_length_decr       µs      7.30     115        115       58.8       60.0   n/a      7.24           5.98        59.1         14.1      83.0      20.8      71.1            25.5          17.8
array_hole_length_decr  µs     15.7      124        127       58.0      102     n/a      7.17           5.86        88.0         46.8     148        44.9      64.9            24.7          17.4
array_push              µs      7.91      92.0       93.5     13.0       73.8   n/a      8.75           3.20        39.7          6.93    115        11.9      56.5             7.44          0.916
array_pop               µs      6.19      74.9       74.7     28.4       81.3   n/a      9.31           2.93        68.7         14.5      66.2      20.0      61.5             8.23          1.27
typed_array_read        ns     57.4      411        418       84.3      286     n/a     40.6            7.42       155           61.0     284        63.2     356              81.1           5.78
typed_array_write       ns     24.2      428        406      103        498     n/a     26.5            9.71       147           48.9     613        54.7     381              74.5           1.33
arguments_read          ns    153       3644       3694      212       2098     n/a    178             18.3        855          136          n/a    288      1159             214            26.1
arguments_strict_read   ns    152       3531       4045      297       2257     n/a    312             24.0        612          132          n/a    256      1200             205            26.2
global_read             ns     10.7      162        165       18.1       78.3   n/a     10.5            3.16        48.5          9.63    106        26.7     119              16.6           0.684
global_write            ns      7.14     268        248       16.3      131     n/a      6.94           6.10        49.8          6.85    142        14.4     130              15.7           0.828
global_write_strict     ns      7.01     302        302       16.0      125     n/a      7.26           7.14        52.2          6.53    143        14.7     132              15.4           0.820
local_destruct          ns     88.8     1330        932      135       2324     n/a    117             93.1        600          136      4220       202      4304             260             7.25
global_destruct         ns    115       1823       1270      121       2215     n/a    131            108          554          128      1401       173      4025             203            13.1
global_destruct_strict  ns    117       1300       1295      116       3287     n/a    114            106          545          127      1301       171      4164             216            13.8
global_func_call        ns     33.5      305        320       71.0      244     n/a     17.4            3.01       174           27.2     225        57.0     255              70.9           0.543
func_call               ns     25.3      249        255       62.9      232     n/a     14.6           22.9        202           27.2     183        57.1     222              68.4           0.510
func_closure_call       ns     22.9      309        276       78.2      292     n/a     86.0           29.0        182           30.2     201        64.3     268              75.4          10.3
int_arith               µs      4.33      78.7       78.5      7.77      34.8   n/a      3.53           1.56        28.9          4.24     49.3       9.29     41.7             9.13          0.335
float_arith             µs      7.49     142        145       10.4       46.5   n/a      4.07           1.43        30.8          6.15     64.6      12.4      56.8            17.6           0.741
map_set_string          µs    114        528        431      101        522     n/a    122            100          391          142       491       132       469              54.6          21.9
map_set_int             µs     67.2      280        273       76.8      439     n/a     84.1           70.9        233           69.8    4927        81.2     323              59.3          14.3
map_set_bigint          µs     98.0      413        416      147           n/a  n/a    106             71.9        313           87.9    9143        88.8     499             109            76.5
map_delete              µs    166        472        446      104        701     n/a    137            111          390          158          n/a    147       617              68.0          22.3
weak_map_set            µs     62.8   152089     116733     2218        189     n/a     66.5           95.3        140           57.4        n/a     44.5     223              41.7          19.9
weak_map_delete         µs    120       4695       3826      133        549     n/a    192            178          303           87.2        n/a    105       513              82.5          35.0
array_for               ns    527       7084       7056      822       4029     n/a    430            146         2787          451      4932      1074      5257            1212           101
array_for_in            µs      1.40      24.0       24.7      3.35       9.92  n/a      0.789          0.717        8.13         2.65     12.4       3.38      6.38            1.39          1.16
array_for_of            ns    767       5994       5897      815       5139     n/a    378            269         4131          809      4900      1338     52278            2271           276
math_min                µs     13.6      108        106       23.8       75.0   n/a     13.5            1.44        67.5         15.9      83.7      15.9     127              27.7           0.880
regexp_ascii            µs    101        874        891      176        442     n/a    108            105          265          144      1043       109       397              42.1          28.2
regexp_utf16            µs    136        956       1986      210        403     n/a    123            126          251          164      1246       191       743              46.4          28.8
regexp_replace          µs    128        909        940      294        594     n/a    166            131          459          254      5028       603      1856              77.2          62.2
string_length           ns     15.8      412        365       18.7      109     n/a      8.85           2.80        79.6          9.99    111        26.7     145              29.0          21.7
string_build1           µs      7.09      79.1       79.4     30.7      137     n/a     14.6           13.9         31.7          9.74    111        12.3      50.0            10.9           2.31
string_build1x          µs      6.55      81.1       92.1     35.4      437     n/a     72.4           15.4         37.2          9.78    109        12.0      48.0            10.5           2.21
string_build2c          µs      9.38     149        129       36.4      284     n/a     13.7           13.8         35.3         10.6     125        14.8      53.0            10.7           2.23
string_build2           µs      6.72      76.1       76.6     30.5      128     n/a     26.8           14.8         64.8         12.1     122        38.5      49.8            10.7           2.31
string_build3           µs      7.15     173        125       33.0      258     n/a     26.3           25.5         56.5         26.9     113        26.0      71.5            13.2           2.31
string_build4           µs     29.6       83.1       83.8     32.9      140     n/a     28.1           18.0         67.4         37.3     135        39.9      57.0            11.1           2.29
string_build_large1     µs    163       1786       1612      547     135243     n/a    280            335         1466          204     26454       707      1016             222           145
string_build_large2     µs    180       1860       1951      471     137320     n/a    553            502         1413          832     26948       748      1325             249           178
string_concat           ns    247       2605       1862     1801       1980     n/a   1841           1768         1043          532      3494       647      3825             203           221
string_array_join       ns    280       1713       1541      546        704     n/a    957           1413          904          344      1828       622       523             244           228
string_template         ns    117        691        699     1404       1590     n/a    397            561          792          317      2924       380      1029             272           126
int_to_string           ns     36.8      218        220       79.4      215     n/a     82.0           58.8        170           65.3     277        61.5     116              38.9          10.2
int_toString            ns     55.1      359        358      113        283     n/a     84.0           63.6        294           72.9     374        84.4     364              47.6          16.7
float_to_string         ns    130        459        456      247        242     n/a    185            166          851          151       940       412       402             131            86.8
float_toString          ns    148        463        458      328        327     n/a    178            142          818          149      1022       415       642             146            98.5
float_toFixed           ns    202       1644       1566      418        438     n/a    202            172          514          205       696       201       676             248           204
float_toPrecision       ns    256        612        587     1555        595     n/a    213            165          527          228       736       220       692             179           127
float_toExponential     ns    224        612        580     1525        593     n/a    221            181          545          233       740       225       694             175           122
string_to_int           ns      9.77     109        119       50.2       54.4   n/a     14.5            1.30       116           48.5     159        62.3      61.4            14.2           3.57
string_to_float         ns     11.4      123        154       49.9       70.0   n/a     29.3            3.46       154           91.2     174        86.6      82.7            31.9          20.5
bigint32_arith          µs      7.53     186        194      115        188     n/a      6.87           1.44        77.3         37.7     132        17.8      97.0            20.0           3.27
bigint64_arith          µs     18.1      185        191      109        175     n/a      7.16           1.60        84.7         43.3     169        25.2     101              22.7          20.5
bigint256_arith         µs     52.4      199        198      123        190     n/a     75.6           56.8        153          102       289        60.4     183              35.7          22.0
```

<!-- END jsbench Micro.time -->

## Missing results

<!-- BEGIN jsbench missing -->

- otto in V8 benchmark suite v7 (RegExp): `regexp.js: Line 1096:7 Invalid regular expression: re2: Invalid (?=) <lookahead> (and 1 more errors)`
- QJS in V8 benchmark suite v7 (Encrypt, Decrypt): `ReferenceError: setupEngine is not defined`
- QJS in V8 benchmark suite v7 (Earley, Boyer): `SyntaxError: Octal escape sequences are not allowed in strict mode`
- Paserati in QuickJS microbench (date_parse): `Runtime Error at date_parse (microbench.js:216:42): Uncaught exception: TypeError: d1.toGMTString is not a function`
- Paserati in QuickJS microbench (map_set_bigint): `Runtime Error at map_set_bigint (microbench.js:837:42): Uncaught exception: Error: bug in Map`
- otto in QuickJS microbench (all 74): `microbench.js: Line 91:18 Unexpected token ) (and 917 more errors)`
- QJS in QuickJS microbench (arguments_read, arguments_strict_read): `ReferenceError: sum is not defined`
- QJS in QuickJS microbench (map_delete, weak_map_set, weak_map_delete): `ReferenceError: len is not defined`

<!-- END jsbench missing -->

## Environment

<!-- BEGIN jsbench environment -->

|  | V8 benchmark suite v7 | QuickJS microbench |
| --- | --- | --- |
| date | 2026-12-10T02:13:30+09:00 | 2026-12-10T02:17:45+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.6.0-alpha.0.20261209164147-a6837c8f6141 | v0.6.0-alpha.0.20261209164147-a6837c8f6141 |
| github.com/dop251/goja | v0.0.0-20261203221755-2444fb574d84 | v0.0.0-20261203221755-2444fb574d84 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.28.0 | v0.28.0 |
| github.com/liustack/beastjs | v0.36.0 | v0.36.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/goccy/go-spidermonkey | v0.5.0 | v0.5.0 |
| github.com/tommie/v8go | v0.45.0 | v0.45.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 8.79 7.03 6.42 | 8.65 7.27 6.64 |
| load-end | 8.65 7.27 6.64 | 9.97 7.27 6.66 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
