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
Richards      1.00    5.74   7.08  1.26    6.84     40.7   1.03           0.191        3.76         1.13      5.83   1.75    6.13             1.31           0.0504
DeltaBlue     1.00    6.71   8.44  1.76    8.13     63.0   1.30           0.169        5.52         1.82      7.77   2.42    8.25             1.73           0.0217
Encrypt       1.00   11.6   14.3   1.70    6.55     57.7   1.02           0.221        3.83         1.26       n/a   2.16    5.99             1.87           0.0432
Decrypt       1.00   11.8   14.7   1.76    6.77     61.0   1.05           0.228        3.88         1.34       n/a   2.23    6.12             1.94           0.0418
RayTrace      1.00   12.0   14.3   1.63   11.0      47.3   1.10           0.300        5.71         1.61     11.8    2.46    7.37             1.33           0.0431
Earley        1.00    6.19   7.40  1.16    5.33     42.5   1.02           0.593        3.72         1.52       n/a   1.98    3.65             0.798          0.0501
Boyer         1.00    7.11   9.03  1.16    6.81     50.6   0.847          0.409        3.79         1.03       n/a   1.84    4.89             1.02           0.0662
RegExp        1.00   14.7   15.1   1.47    8.57       n/a  0.960          0.335       12.6          1.75     40.1   10.0     8.82             0.836          0.308
Splay         1.00    4.19   6.30  1.07    4.57     30.3   0.992          0.617        2.97         0.976     5.60   1.52    4.56             0.845          0.235
NavierStokes  1.00   14.8   19.0   1.41    7.29     81.2   1.03           0.258        4.83         1.30     12.7    2.31    8.99             2.49           0.153
Geomean       1.00    8.73  10.8   1.42    7.00     50.8   1.03           0.302        4.62         1.34     10.7    2.41    6.23             1.32           0.0707
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.29     7.41     9.12    1.63     8.84      52.5     1.33           0.246        4.85         1.45      7.51     2.26     7.91            1.69           0.0650
DeltaBlue     ms      1.69    11.3     14.3     2.97    13.8      107       2.18           0.287        9.32         3.09     13.2      4.11    13.9             2.92           0.0365
Encrypt       ms      1.69    19.7     24.1     2.88    11.0       97.8     1.71           0.373        6.44         2.13       n/a     3.65    10.1             3.15           0.0732
Decrypt       ms     30.5    361      448      53.6    206       1862      32.2            6.96       118           40.6        n/a    68.0    186              59.0            1.27
RayTrace      ms      8.23    98.8    117      13.4     90.5      385       8.93           2.48        47.0         13.2      97.0     20.2     60.6            11.0            0.355
Earley        ms      1.93    12.0     14.2     2.24    10.2       80.4     1.93           1.14         7.14         2.93       n/a     3.81     7.02            1.51           0.0951
Boyer         ms     29.7    211      269      34.5    203       1507      25.0           12.1        113           30.6        n/a    54.8    144              30.3            1.96
RegExp        ms     14.0    207      211      20.6    120           n/a   13.4            4.70       176           24.5     561      141      124              11.7            4.32
Splay         µs    692     2858     4343     737     3158      21368     689            428         2052          675      3878     1046     3111             577            160
NavierStokes  ms     18.7    279      358      26.5    136       1524      19.4            4.82        90.3         24.4     237       43.2    168              46.6            2.88
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     18.4     18.6    2.06     9.60    n/a   0.538          0.600        6.35         1.07       9.52   1.91     11.7            2.63           0.250
empty_down_loop         1.00     18.0     18.3    2.06    11.2     n/a   0.485          0.611        6.20         1.06       9.37   1.91     11.7            2.26           0.250
empty_down_loop2        1.00     21.2     21.5    1.97    11.0     n/a   1.98           0.239        7.24         1.65      15.2    2.48     11.5            2.81           0.247
empty_do_loop           1.00     20.3     20.4    2.07    12.2     n/a   0.487          0.621        6.15         1.06       9.36   2.52      7.65           2.26           0.251
date_now                1.00      2.89     2.90   0.877    1.97    n/a   0.938          0.883        1.96         0.961      3.68   0.566     3.83           0.742          0.624
date_parse              1.00      2.24     2.34   1.49      n/a    n/a   1.05           1.06         5.34         1.06       5.86   2.00      2.39           2.72           2.54
prop_read               1.00     15.9     16.4    1.54    10.9     n/a   0.840          0.250        5.38         1.01      10.4    2.32     10.1            1.79           0.0969
prop_write              1.00     15.4     20.6    1.37    14.3     n/a   0.882          0.257        6.78         1.25      13.5    2.33     15.1            2.30           0.0761
prop_update             1.00     32.4     39.5    4.16    25.3     n/a   1.02           0.223       12.4          2.70      29.7    3.89     26.4            5.47           0.223
prop_create             1.00     10.5     10.4    2.26    12.9     n/a   1.88           1.30         5.00         1.53      11.5    2.32      3.44           0.943          0.371
prop_clone              1.00     34.8     34.7    1.79    14.3     n/a   0.970          1.04        13.9          3.82      22.5    7.84     50.7            0.262          0.201
prop_delete             1.00      8.69     8.74   1.81    11.8     n/a   1.07           1.06         3.86         1.48       6.18   1.92     12.1            0.843          0.705
array_read              1.00     14.6     15.3    2.15     8.93    n/a   0.859          0.267        5.33         1.01      10.9    2.34     11.9            2.82           0.175
array_write             1.00     13.5     13.9    1.44    12.9     n/a   0.829          0.425        6.75         1.28      36.6    1.90     15.5            3.75           0.0797
array_update            1.00     31.5     32.7    5.17    20.5     n/a   1.01           0.785       11.0          4.11      38.3    4.12     37.9            8.28           0.207
array_prop_create       1.00     15.8     17.0    3.34     6.95    n/a   1.19           0.693        4.05         1.29      14.0    1.81      7.99           2.11           0.285
array_slice             1.00     64.6     64.6    4.01    18.3     n/a   3.31           3.41        38.6          2.26      48.6   18.7       1.11           0.212          0.166
array_length_read       1.00     15.6     18.1    1.74     9.94    n/a   0.916          0.286        6.81         1.13      11.2    2.58     11.2            2.01           0.263
array_length_decr       1.00     14.1     15.3    8.13     8.11    n/a   0.940          0.646        8.43         2.02      11.8    2.94      9.21           3.50           2.42
array_hole_length_decr  1.00      9.28     9.86   4.59     7.71    n/a   0.529          0.371        6.90         3.51      11.1    3.57      5.20           1.99           1.37
array_push              1.00     11.1     12.7    1.72     9.48    n/a   0.820          0.236        5.34         0.944      8.93   1.59      7.77           1.05           0.130
array_pop               1.00     11.4     12.5    4.88    13.5     n/a   0.895          0.387       12.1          2.55      11.7    3.46     10.4            1.47           0.213
typed_array_read        1.00      8.30     8.83   1.66     6.06    n/a   0.838          0.150        3.35         1.38       6.08   1.35      7.67           1.66           0.0998
typed_array_write       1.00      9.26    14.8    3.35    16.9     n/a   0.964          0.337        5.47         1.80      22.9    2.03     13.6            2.53           0.143
arguments_read          1.00     22.5     23.7    1.41    11.4     n/a   1.12           0.130        5.70         0.881       n/a   1.84      7.23           1.32           0.172
arguments_strict_read   1.00     21.5     21.6    1.41    11.7     n/a   1.14           0.130        3.81         0.843       n/a   1.54      7.25           1.25           0.172
global_read             1.00     14.6     15.4    1.63     7.32    n/a   0.901          0.269        4.19         0.831      9.42   2.42     10.9            1.49           0.0642
global_write            1.00     35.3     34.8    2.41    20.0     n/a   1.04           0.840        7.57         1.01      21.1    2.18     19.9            2.35           0.124
global_write_strict     1.00     50.4     42.9    2.38    19.1     n/a   1.04           0.842        7.55         1.03      21.3    2.18     19.7            2.45           0.124
local_destruct          1.00      6.86     9.82   1.45    24.6     n/a   1.17           0.839        7.46         1.70      49.4    2.41     48.2            2.39           0.0917
global_destruct         1.00      7.09     9.09   0.881   16.7     n/a   0.704          0.639        4.83         1.20      13.3    1.73     40.2            1.96           0.126
global_destruct_strict  1.00     10.1     12.8    1.06    19.6     n/a   0.842          0.763        5.12         1.21      13.0    1.66     39.2            1.89           0.129
global_func_call        1.00     18.0     18.1    4.05    14.5     n/a   1.06           0.176       10.7          1.68      13.8    3.55     15.9            4.01           0.0289
func_call               1.00     16.5     16.3    4.26    15.5     n/a   0.998          0.192       11.7          1.80      12.2    3.93     14.5            4.41           0.0345
func_closure_call       1.00     17.8     17.6    5.23    20.3     n/a   1.20           1.43        12.7          2.25      13.8    4.46     17.8            4.58           0.284
int_arith               1.00     20.3     23.6    2.29    10.2     n/a   1.08           0.389        7.85         1.20      12.0    2.79     12.1            2.73           0.0991
float_arith             1.00     28.2     32.5    2.29    10.8     n/a   1.01           0.354        7.67         1.50      14.2    3.00     14.0            4.06           0.174
map_set_string          1.00      2.55     2.57   0.606    3.24    n/a   0.634          0.405        2.49         0.894      3.02   0.846     2.86           0.353          0.129
map_set_int             1.00      3.85     4.13   1.12     6.16    n/a   0.968          0.764        3.54         1.07      73.2    1.24      4.85           0.872          0.210
map_set_bigint          1.00      2.65     2.71   0.925     n/a    n/a   0.570          0.366        2.11         0.573     59.1    0.568     3.11           0.737          0.494
map_delete              1.00      2.45     2.57   0.589    3.85    n/a   0.651          0.427        2.20         0.922       n/a   0.763     2.75           0.328          0.140
weak_map_set            1.00   2933     2269     37.5      2.98    n/a   0.993          1.37         2.27         0.928       n/a   0.753     3.58           0.639          0.296
weak_map_delete         1.00    233       57.2    1.08     4.67    n/a   1.42           1.20         2.74         0.795       n/a   0.974     4.10           0.728          0.315
array_for               1.00     11.4     13.7    1.59     7.74    n/a   0.810          0.253        5.46         0.904      8.99   2.08     10.2            2.40           0.183
array_for_in            1.00     21.8     23.9    3.59    10.1     n/a   0.832          0.783        8.59         2.86      12.9    3.66      8.41           1.50           1.27
array_for_of            1.00     12.6     16.9    2.34    14.6     n/a   1.09           0.742       11.8          2.39      13.6    3.89    150              6.67           0.723
math_min                1.00      6.65     7.52   1.68     5.32    n/a   0.976          0.0981       4.85         1.11       5.98   1.09      8.27           1.20           0.0192
regexp_ascii            1.00      8.51     8.92   1.87     4.32    n/a   1.01           0.630        2.63         1.45      10.6    1.16      4.17           0.435          0.275
regexp_utf16            1.00      7.95     8.38   1.88     3.88    n/a   1.11           0.745        2.48         1.56      10.4    1.26      3.81           0.400          0.252
regexp_replace          1.00      6.61     6.99   2.15     3.75    n/a   1.18           0.774        3.57         2.00      41.3    4.91     15.2            0.632          0.514
string_length           1.00     18.9     28.8    1.56     9.31    n/a   0.773          0.238        6.96         0.857      9.47   2.33      9.90           2.19           0.237
string_build1           1.00     10.4     12.0    4.27    17.7     n/a   0.975          0.849        4.77         1.49      17.1    1.82      7.81           1.73           0.356
string_build1x          1.00     10.6     12.3    4.51    18.0     n/a   1.01           0.870        5.22         1.60      18.4    1.99      8.11           1.82           0.375
string_build2c          1.00     10.1     11.4    4.23    24.6     n/a   0.954          0.976        5.03         1.52      19.7    2.14      7.93           1.70           0.351
string_build2           1.00     10.7     12.1    4.41    17.6     n/a   0.978          0.855       10.3          1.90      19.5    6.09      8.32           1.83           0.377
string_build3           1.00     10.5     11.8    3.06    15.1     n/a   1.71           1.27         8.17         3.63      16.4    4.20      6.81           1.67           0.314
string_build4           1.00      2.59     3.03   1.10     4.46    n/a   0.939          0.195        2.46         1.30       4.63   1.46      2.10           0.411          0.0853
string_build_large1     1.00      9.26    10.2    3.52   678       n/a   0.907          1.05         9.77         1.30     180      4.73      6.92           1.52           1.01
string_build_large2     1.00      9.59    10.5    2.58   611       n/a   1.38           1.00         8.66         4.37     167      4.32      5.91           1.54           0.889
string_concat           1.00      7.79     7.65   7.73     8.60    n/a   1.33           1.28         5.19         2.77      18.0    3.62     19.1            0.949          0.861
string_array_join       1.00      6.82     6.99   2.63     3.45    n/a   0.854          0.702        4.23         1.57       8.73   2.95      2.54           1.18           1.09
string_template         1.00      5.24     5.42   8.99    11.5     n/a   3.23           1.79         5.97         2.39      21.9    2.80      7.77           2.05           1.10
int_to_string           1.00      6.01     6.07   2.15     6.05    n/a   1.56           1.00         4.71         1.96       7.83   1.78      3.33           0.998          0.291
int_toString            1.00      7.64     7.55   2.07     5.84    n/a   1.49           0.751        6.05         1.55       8.08   1.81      7.30           0.945          0.309
float_to_string         1.00      4.30     4.32   2.23     2.29    n/a   0.965          0.993        6.31         1.41       8.38   3.81      3.81           1.20           0.793
float_toString          1.00      4.06     4.04   2.18     2.75    n/a   1.02           0.898        6.82         1.28       8.87   3.70      5.61           1.18           0.798
float_toFixed           1.00      8.21     8.27   2.13     2.35    n/a   1.01           0.852        2.60         1.04       3.95   1.04      3.61           1.32           0.964
float_toPrecision       1.00      3.14     3.18   8.00     2.99    n/a   1.04           0.862        2.95         1.26       4.06   1.22      3.82           0.979          0.705
float_toExponential     1.00      3.10     3.14   8.01     3.03    n/a   1.15           0.923        2.97         1.27       4.06   1.25      3.88           0.952          0.680
string_to_int           1.00      8.89    12.1    5.25     5.70    n/a   1.43           0.134       11.9          4.85      16.4    5.93      5.95           1.43           0.365
string_to_float         1.00     10.6     10.9    4.43     6.23    n/a   1.54           0.296       13.7          8.13      15.6    6.10      6.80           2.53           1.66
bigint32_arith          1.00     24.7     25.9   16.5     24.4     n/a   1.04           0.216       10.2          4.98      15.4    2.73     14.9            2.98           0.479
bigint64_arith          1.00     22.8     24.0   14.6     22.3     n/a   1.01           0.226       12.0          6.11      22.8    3.62     14.1            3.18           2.76
bigint256_arith         1.00      3.23     3.37   2.15     3.18    n/a   1.25           0.994        2.83         1.84       5.06   1.09      3.26           0.673          0.413
Geomean                 1.00     11.9     12.6    2.58    10.0     n/a   1.02           0.539        5.80         1.57      13.8    2.30      8.56           1.53           0.288
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.14      39.5       39.9      4.41      20.4   n/a      1.16           1.29        13.6          2.30     20.2       4.05     25.1             5.62           0.536
empty_down_loop         ns      2.14      38.6       39.0      4.41      23.9   n/a      1.04           1.33        13.3          2.27     19.9       4.09     25.0             4.84           0.536
empty_down_loop2        ns      2.18      46.3       46.8      4.28      23.9   n/a      4.33           0.520       15.8          3.59     33.0       5.32     25.0             6.11           0.537
empty_do_loop           ns      2.15      43.3       43.9      4.41      26.2   n/a      1.05           1.33        13.2          2.28     20.1       5.41     16.4             4.84           0.537
date_now                ns     40.6      118        119       35.6       79.9   n/a     37.5           35.6         79.2         39.0     145        23.1     156              29.5           24.6
date_parse              µs      1.43       3.19       3.33     2.14        n/a  n/a      1.50           1.51         7.66         1.51      8.38      2.89      3.40            3.90           3.63
prop_read               ns     11.5      183        188       17.7      125     n/a      9.64           2.84        61.7         11.6     119        26.6     115              20.5            1.11
prop_write              ns      7.00     108        144        9.55      99.4   n/a      6.16           1.80        47.4          8.67     94.6      16.4     105              16.1            0.534
prop_update             ns      6.90     224        273       28.6      177     n/a      7.05           1.53        85.5         18.6     206        26.8     181              37.7            1.53
prop_create             ns    237       2492       2472      535       3067     n/a    449            310         1187          365      2739       552       815             224             87.9
prop_clone              ns     99.1     3457       3433      177       1414     n/a     96.4          103         1375          379      2242       776      5020              26.0           20.0
prop_delete             ns    582       5055       5091     1052       6770     n/a    618            615         2270          865      3592      1119      7022             490            406
array_read              ns     26.0      378        395       55.8      232     n/a     22.3            6.94       138           28.0     285        61.2     310              73.0            5.29
array_write             ns     16.6      224        231       24.0      214     n/a     13.8            7.06       112           21.3     612        31.7     258              62.5            1.34
array_update            ns     15.3      479        496       79.1      314     n/a     15.4           12.0        168           62.2     584        62.2     576             126              3.16
array_prop_create       µs      6.43     106        109       21.6       44.7   n/a      7.71           4.47        26.1          8.33     90.0      11.7      51.4            13.7            2.12
array_slice             ns    542      34768      35039     2188       9917     n/a   1819           1831        20899         1216     26297     10149       704             115             89.6
array_length_read       ns     10.2      159        185       17.7      101     n/a      9.33           2.91        69.3         11.6     115        26.5     114              20.5            2.68
array_length_decr       µs      7.10      99.6      108       58.5       57.6   n/a      6.67           4.58        59.7         14.3      84.0      20.9      66.8            24.8           17.1
array_hole_length_decr  µs     12.5      117        125       57.4       95.6   n/a      6.67           4.62        86.2         43.7     137        44.5      64.9            24.8           17.2
array_push              µs      7.05      78.2       89.1     12.2       66.5   n/a      5.78           1.66        37.6          6.65     62.9      11.1      54.5             7.42           0.917
array_pop               µs      5.69      64.9       70.7     27.7       76.8   n/a      5.09           2.19        68.6         14.5      66.7      19.8      59.2             8.39           1.21
typed_array_read        ns     46.2      383        416       76.5      278     n/a     38.7            7.36       155           63.4     281        62.2     354              77.6            4.69
typed_array_write       ns     26.8      250        398       89.6      452     n/a     25.9            9.04       144           49.3     615        54.7     370              67.9            3.90
arguments_read          ns    150       3373       3556      212       1712     n/a    167             19.4        851          133          n/a    274      1080             199             25.9
arguments_strict_read   ns    150       3283       3295      214       1767     n/a    170             19.5        578          127          n/a    233      1083             187             25.6
global_read             ns     10.8      158        166       17.7       79.1   n/a      9.71           2.95        45.3          8.98    102        26.2     117              16.2            0.691
global_write            ns      6.46     231        224       15.6      130     n/a      6.75           5.45        49.1          6.54    138        14.2     129              15.3            0.804
global_write_strict     ns      6.47     332        285       15.4      123     n/a      6.65           5.43        48.9          6.64    137        14.2     128              15.9            0.807
local_destruct          ns     79.0      543        759      112       1940     n/a     90.7           64.8        577          134      3815       190      3804             188              7.24
global_destruct         ns    116        818       1052      102       1934     n/a     82.8           75.4        511          120      1296       171      3912             190             13.8
global_destruct_strict  ns    100       1023       1262      106       2010     n/a     84.4           76.2        512          128      1305       166      3917             189             12.9
global_func_call        ns     16.3      292        294       65.8      235     n/a     17.5            2.88       176           27.3     226        57.6     259              65.1            0.475
func_call               ns     14.7      242        240       62.5      230     n/a     14.6            2.87       172           26.4     180        57.5     213              64.7            0.500
func_closure_call       ns     13.8      244        240       71.9      279     n/a     16.5           19.3        174           31.9     190        62.2     245              63.0            3.91
int_arith               µs      3.40      69.4       80.5      7.78      34.7   n/a      3.84           1.41        26.7          4.08     40.9       9.45     41.2             9.26           0.336
float_arith             µs      4.05     114        132        9.27      43.7   n/a      4.11           1.43        31.1          6.06     57.7      12.2      56.8            16.4            0.704
map_set_string          µs    153        398        400       93.9      493     n/a     96.3           62.1        380          138       463       131       439              54.7           19.9
map_set_int             µs     62.7      244        259       70.7      391     n/a     60.7           47.9        219           67.3    4591        77.7     304              54.7           13.2
map_set_bigint          µs    146        390        396      137           n/a  n/a     83.2           53.4        315           83.6    8698        83.5     453             109             72.9
map_delete              µs    172        420        438      101        655     n/a    112             73.0        379          157          n/a    130       467              57.6           24.2
weak_map_set            µs     61.3   176273     139167     2297        180     n/a     60.5           82.3        138           55.8        n/a     45.2     215              39.6           18.1
weak_map_delete         µs    110      26292       7274      118        513     n/a    154            130          301           87.4        n/a    107       450              79.7           34.2
array_for               ns    522       5956       7125      830       4051     n/a    423            132         2857          469      4694      1086      5285            1248             95.0
array_for_in            ns    933      20378      22298     3349       9416     n/a    777            731         8017         2671     12049      3421      7824            1401           1182
array_for_of            ns    351       4410       5934      821       5137     n/a    383            262         4158          838      4795      1368     52839            2324            254
math_min                µs     14.1       95.3      107       23.7       75.4   n/a     13.7            1.44        68.3         16.2      85.4      15.8     117              17.1            0.271
regexp_ascii            µs     95.2      803        849      182        411     n/a     95.7           59.6        250          137      1010       109       396              42.3           26.7
regexp_utf16            µs    103        832        860      195        401     n/a    115             77.0        253          161      1073       132       390              41.4           26.2
regexp_replace          µs    122        806        852      263        457     n/a    145             94.7        437          245      5029       598      1855              77.0           62.7
string_length           ns     11.5      215        331       17.9      107     n/a      8.80           2.73        79.8          9.77    109        26.7     114              25.1            2.72
string_build1           µs      6.45      65.3       73.7     27.4      107     n/a      5.87           5.07        30.8          9.61    109        11.6      49.2            10.7            2.19
string_build1x          µs      5.89      62.7       72.2     26.5      106     n/a      5.93           5.12        31.0          9.50    108        11.7      47.7            10.7            2.20
string_build2c          µs      6.24      63.0       70.7     26.4      153     n/a      5.90           6.04        31.2          9.47    123        13.3      49.1            10.8            2.19
string_build2           µs      5.97      63.9       72.1     26.3      105     n/a      5.84           5.10        62.6         11.9     118        36.4      49.6            10.9            2.24
string_build3           µs      7.08      73.4       82.4     21.8      107     n/a     12.1            8.84        57.1         25.6     114        29.3      48.0            11.9            2.22
string_build4           µs     26.0       69.2       78.8     28.7      116     n/a     24.6            5.08        63.9         33.8     122        37.9      55.8            11.0            2.22
string_build_large1     µs    145       1328       1468      506     100970     n/a    130            150         1401          186     26355       690      1034             219            145
string_build_large2     µs    163       1568       1717      421      99719     n/a    226            164         1414          713     27247       705       967             252            145
string_concat           ns    196       1523       1503     1502       1658     n/a    256            248         1001          536      3481       722      3756             187            167
string_array_join       ns    201       1450       1400      527        697     n/a    172            142          853          316      1758       608       509             236            219
string_template         ns    125        659        681     1130       1439     n/a    406            224          750          299      2745       351       977             258            138
int_to_string           ns     35.0      210        213       75.2      212     n/a     54.6           35.2        165           68.6     274        62.4     117              35.1           10.2
int_toString            ns     46.6      356        352       96.4      272     n/a     69.5           35.0        282           73.6     376        84.6     344              44.1           14.4
float_to_string         ns    105        453        455      233        242     n/a    101            105          665          148       880       400       400             126             82.6
float_toString          ns    113        459        461      248        310     n/a    114            101          772          146      1008       419       637             132             90.3
float_toFixed           ns    187       1535       1546      400        439     n/a    189            159          487          195       707       191       660             238            180
float_toPrecision       ns    181        575        585     1461        542     n/a    189            156          534          230       740       224       698             178            124
float_toExponential     ns    182        547        556     1439        553     n/a    207            168          542          229       740       227       691             174            123
string_to_int           ns      9.55      85.8      115       50.1       54.9   n/a     13.7            1.31       114           46.8     157        56.4      57.1            13.7            3.48
string_to_float         ns     11.3      118        123       50.1       70.4   n/a     17.4            3.44       154           91.1     176        69.8      76.4            28.5           18.7
bigint32_arith          µs      6.45     159        168      106        157     n/a      6.68           1.39        65.5         32.4      98.9      17.7      96.8            19.3            3.18
bigint64_arith          µs      6.98     159        167      101        158     n/a      7.22           1.58        83.9         42.8     159        25.6      98.9            22.2           20.2
bigint256_arith         µs     53.2      172        183      115        171     n/a     66.2           53.0        149           98.1     269        58.1     174              35.9           22.0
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
| date | 2026-12-23T21:22:07+09:00 | 2026-12-23T21:33:45+09:00 |
| os | macOS 27.3.1 | macOS 27.3.1 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.7.0-alpha.0.20261223121444-5286a454de4c | v0.7.0-alpha.0.20261223121444-5286a454de4c |
| github.com/dop251/goja | v0.0.0-20261220122146-9812e7653544 | v0.0.0-20261220122146-9812e7653544 |
| github.com/grafana/sobek | v0.0.0-20261214135830-32fe722227d3 | v0.0.0-20261214135830-32fe722227d3 |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.48.0 | v0.48.0 |
| modernc.org/quickjs | v0.28.0 | v0.28.0 |
| github.com/liustack/beastjs | v0.36.4 | v0.36.4 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/goccy/go-spidermonkey | v0.5.0 | v0.5.0 |
| github.com/tommie/v8go | v0.46.0 | v0.46.0 |
| rounds | 3 | 3 |
| benchtime | 1s | 200ms |
| load-start | 3.57 4.34 4.37 | 3.44 3.38 3.69 |
| load-end | 3.44 3.38 3.69 | 6.53 4.29 3.93 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
