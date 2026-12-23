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
Richards      1.00    5.90   7.22  1.27    6.96     40.6   1.01           0.191        3.66         1.13      5.90  1.77     6.50             1.32           0.0494
DeltaBlue     1.00    6.95   8.51  1.90    8.12     63.7   1.30           0.171        5.51         1.90      7.79  2.44     8.22             1.72           0.0219
Encrypt       1.00   11.7   14.2   1.73    6.63     64.1   1.02           0.227        3.90         1.33       n/a  2.24     6.13             1.86           0.0434
Decrypt       1.00   11.8   14.5   1.77    6.73     59.7   1.04           0.227        3.87         1.32       n/a  2.41     6.11             1.95           0.0420
RayTrace      1.00   12.0   14.1   1.61   10.5      46.3   1.10           0.290        5.64         1.57     11.6   2.39     7.18             1.29           0.0429
Earley        1.00    6.19   7.20  1.18    5.19     41.1   1.01           0.584        3.77         1.52       n/a  2.19     3.91             0.794          0.0512
Boyer         1.00    7.29   9.40  1.20    6.82     51.5   0.846          0.428        3.82         1.02       n/a  1.85     4.93             1.04           0.0681
RegExp        1.00   13.5   13.8   1.37    7.95       n/a  0.913          0.331       12.0          1.66     37.9   9.45     8.36             0.779          0.289
Splay         1.00    4.35   6.94  1.09    4.65     31.7   1.02           0.647        3.02         1.02      5.72  1.53     5.48             0.856          0.231
NavierStokes  1.00   14.9   19.1   1.43    7.30     79.2   1.02           0.251        4.77         1.29     12.6   2.30     8.91             2.46           0.154
Geomean       1.00    8.77  10.8   1.43    6.92     51.2   1.02           0.303        4.60         1.35     10.6   2.44     6.39             1.31           0.0705
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.31     7.56     9.18    1.63     8.81      52.6     1.33           0.249        4.81         1.46      7.53     2.36     8.66            1.76           0.0625
DeltaBlue     ms      1.70    11.6     14.3     3.45    13.8      108       2.23           0.290        9.96         3.19     13.3      4.13    14.0             2.95           0.0379
Encrypt       ms      1.68    19.7     23.9     2.93    11.1      107       1.71           0.380        6.55         2.22       n/a     3.76    10.3             3.17           0.0738
Decrypt       ms     30.7    361      443      54.3    205       1832      32.2            6.99       120           40.6        n/a    74.1    188              59.7            1.28
RayTrace      ms      8.43   102      119      13.5     88.6      390       9.20           2.45        47.9         13.3      97.6     20.2     60.9            10.9            0.358
Earley        ms      1.95    11.8     14.2     2.38    10.3       81.0     1.97           1.14         7.16         2.97       n/a     4.28     7.92            1.52           0.0973
Boyer         ms     29.4    214      276      35.2    200       1516      24.9           12.7        113           30.1        n/a    54.4    145              30.6            2.00
RegExp        ms     15.1    204      208      20.5    119           n/a   13.8            5.00       181           24.9     570      142      127              11.8            4.33
Splay         µs    673     2874     4669     725     3131      21411     683            428         2055          683      3911     1112     3626             583            162
NavierStokes  ms     19.1    284      369      27.3    137       1510      19.5            4.81        90.4         24.4     236       43.9    169              46.9            2.92
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     18.5     18.6    2.08     9.73    n/a   0.545          0.649        6.44         1.09       9.65   1.92     12.4            2.73           0.253
empty_down_loop         1.00     18.0     18.0    2.07    11.2     n/a   0.536          0.761        6.73         1.07       9.44   1.93     11.6            2.26           0.248
empty_down_loop2        1.00     21.0     21.0    2.00    11.0     n/a   1.96           0.241        7.10         1.66      15.6    2.46     11.4            2.86           0.248
empty_do_loop           1.00     19.6     20.5    2.07    12.0     n/a   0.499          0.635        6.00         1.05       9.15   2.42      7.53           2.22           0.246
date_now                1.00      2.99     2.96   0.878    2.06    n/a   0.985          0.910        1.99         1.01       3.72   0.578     3.99           0.736          0.629
date_parse              1.00      2.14     2.25   1.46      n/a    n/a   1.03           1.05         5.37         1.01       5.62   1.90      2.29           2.60           2.46
prop_read               1.00     15.3     15.4    1.47    10.2     n/a   0.787          0.245        5.09         0.988      9.95   2.22      9.68           1.76           0.0896
prop_write              1.00     12.5     16.1    1.13    11.2     n/a   0.712          0.220        5.56         1.03      11.1    1.90     12.3            1.90           0.0620
prop_update             1.00     16.4     19.5    2.12    13.4     n/a   0.518          0.115        6.24         1.37      15.0    1.98     13.2            2.80           0.117
prop_create             1.00     10.3     10.0    2.32    13.6     n/a   1.86           1.26         4.98         1.52      11.3    2.31      3.37           0.920          0.356
prop_clone              1.00     25.6     25.5    1.33    10.4     n/a   0.694          0.767       10.3          2.82      16.5    5.72     37.5            0.194          0.141
prop_delete             1.00     10.7      9.55   1.96    12.4     n/a   1.12           1.14         4.10         1.57       6.45   1.96     13.0            0.876          0.716
array_read              1.00     15.0     15.1    2.18     8.95    n/a   0.852          0.288        5.34         0.969     11.1    2.34     12.0            2.75           0.210
array_write             1.00     11.5     11.7    1.25    11.2     n/a   0.721          0.373        5.91         1.12      31.7    1.64     13.7            3.24           0.0702
array_update            1.00     16.9     17.2    2.88    12.0     n/a   0.552          0.432        5.89         1.95      21.3    2.18     20.8            4.47           0.117
array_prop_create       1.00     15.6     17.3    3.32     7.02    n/a   1.19           0.683        3.98         1.27      13.8    1.81      8.08           2.09           0.286
array_slice             1.00     63.4     62.9    3.99    18.1     n/a   3.22           3.33        38.3          2.27      50.7   18.4       1.14           0.219          0.168
array_length_read       1.00     15.5     17.3    1.73     9.86    n/a   0.894          0.297        6.70         1.13      11.1    2.57     11.2            2.00           0.274
array_length_decr       1.00     14.4     15.0    8.13     8.11    n/a   0.951          0.648        8.57         2.02      11.9    2.95      9.24           3.62           2.42
array_hole_length_decr  1.00      9.19     9.99   4.64     7.98    n/a   0.524          0.361        6.84         3.55      10.9    3.57      5.23           1.98           1.41
array_push              1.00      9.73    11.8    1.49     8.04    n/a   0.685          0.202        4.45         0.803      7.65   1.32      6.55           0.884          0.109
array_pop               1.00      9.76    10.4    4.11    11.4     n/a   0.761          0.333       10.3          2.26      10.7    2.92      9.02           1.20           0.172
typed_array_read        1.00      8.30     8.58   1.66     5.81    n/a   0.845          0.159        3.30         1.29       6.04   1.36      7.60           1.63           0.120
typed_array_write       1.00      9.30    14.3    3.49    17.1     n/a   0.958          0.337        5.25         1.82      23.9    2.03     13.5            2.52           0.0501
arguments_read          1.00     22.7     23.2    1.37    11.8     n/a   1.07           0.127        5.52         0.837       n/a   1.79      6.90           1.36           0.172
arguments_strict_read   1.00     22.0     22.1    1.35    11.4     n/a   1.14           0.129        3.74         0.836       n/a   1.55      7.12           1.25           0.168
global_read             1.00     15.1     15.9    1.65     7.38    n/a   0.916          0.277        4.25         0.820      9.48   2.47     10.8            1.50           0.0639
global_write            1.00     35.5     36.1    2.40    19.0     n/a   1.08           0.843        7.55         1.01      20.9    2.16     19.6            2.31           0.125
global_write_strict     1.00     45.9     42.7    2.36    19.0     n/a   1.04           0.834        7.47         1.02      20.9    2.16     19.5            2.28           0.124
local_destruct          1.00      6.89     9.43   1.43    23.4     n/a   1.12           0.801        7.15         1.63      47.5    2.36     47.9            2.35           0.0903
global_destruct         1.00      8.45    10.9    1.05    19.4     n/a   0.842          0.767        5.22         1.22      13.2    1.73     40.2            1.95           0.134
global_destruct_strict  1.00     10.2     12.2    1.03    19.5     n/a   0.843          0.786        5.23         1.21      13.5    1.70     40.1            1.92           0.135
global_func_call        1.00     13.4     13.2    3.07    10.8     n/a   0.794          0.138        7.97         1.26      10.3    2.67     12.0            2.95           0.0213
func_call               1.00     10.3      9.97   2.59     9.54    n/a   0.608          0.128        7.28         1.09       7.48   2.40      8.88           2.79           0.0202
func_closure_call       1.00     10.3     10.1    3.00    11.8     n/a   0.735          0.815        7.27         1.28       7.97   2.59     10.4            2.61           0.401
int_arith               1.00     20.4     22.6    2.24    10.0     n/a   1.11           0.410        7.84         1.14      11.8    2.67     12.1            2.64           0.0967
float_arith             1.00     19.3     22.0    1.58     7.47    n/a   0.694          0.249        5.24         1.06       9.76   2.08      9.71           2.81           0.123
map_set_string          1.00      3.57     3.67   0.863    4.59    n/a   0.899          0.577        3.55         1.30       4.33   1.23      4.10           0.514          0.188
map_set_int             1.00      3.19     3.39   0.933    5.20    n/a   0.824          0.647        2.97         0.904     60.9    1.04      4.06           0.736          0.192
map_set_bigint          1.00      3.80     3.90   1.33      n/a    n/a   0.823          0.543        3.06         0.824     88.9    0.836     4.47           1.06           0.746
map_delete              1.00      3.23     3.26   0.765    4.92    n/a   0.852          0.568        2.91         1.21        n/a   0.978     3.68           0.441          0.185
weak_map_set            1.00   3368     2593     36.7      3.04    n/a   1.00           1.37         2.25         0.916       n/a   0.743     3.71           0.677          0.289
weak_map_delete         1.00    240       71.7    1.09     4.69    n/a   1.49           1.21         2.71         0.795       n/a   1.01      4.11           0.726          0.316
array_for               1.00     11.4     13.3    1.58     7.68    n/a   0.820          0.254        5.38         0.993      9.17   2.60      9.92           2.39           0.177
array_for_in            1.00     21.8     23.8    3.60     9.77    n/a   0.871          0.741        8.59         2.90      12.8    3.61      6.61           1.47           1.28
array_for_of            1.00     12.7     17.4    2.41    14.9     n/a   1.08           0.767       12.2          2.39      13.9    3.88    152              6.71           0.728
math_min                1.00      6.53     7.36   1.68     5.16    n/a   0.938          0.0987       4.61         1.13       5.85   1.10      8.28           1.20           0.0187
regexp_ascii            1.00      7.97     8.46   1.63     4.01    n/a   0.934          0.587        2.50         1.37      10.0    1.13      4.01           0.428          0.259
regexp_utf16            1.00      7.69     7.95   1.83     3.57    n/a   1.06           0.716        2.36         1.51       9.88   1.17      3.58           0.387          0.245
regexp_replace          1.00      6.48     6.70   2.12     3.78    n/a   1.17           0.748        3.48         1.97      39.9    4.82     15.0            0.625          0.489
string_length           1.00     19.4     28.1    1.52     9.08    n/a   0.715          0.243        6.84         0.834      9.25   2.26      9.75           2.12           0.226
string_build1           1.00     10.7     11.9    4.44    17.8     n/a   0.989          0.852        5.25         1.62      18.6    2.05      8.56           1.86           0.374
string_build1x          1.00     10.8     11.6    4.35    17.0     n/a   0.980          0.827        4.94         1.51      17.4    1.98      8.05           1.79           0.371
string_build2c          1.00     10.0     11.1    4.09    24.5     n/a   0.913          0.945        4.91         1.51      19.2    2.60      7.80           1.72           0.345
string_build2           1.00     10.6     11.9    4.45    24.1     n/a   1.01           0.877       10.6          1.95      20.1    6.49      8.47           1.83           0.381
string_build3           1.00     10.8     11.6    3.18    15.5     n/a   1.60           1.29         8.28         3.71      17.1    3.93      7.00           1.71           0.321
string_build4           1.00      2.64     2.92   1.09     4.40    n/a   0.932          0.194        2.44         1.30       4.60   1.45      2.12           0.413          0.0848
string_build_large1     1.00      8.89    10.1    3.54   697       n/a   0.914          1.02         9.78         1.35     183      4.95      7.28           1.50           1.01
string_build_large2     1.00      9.36    10.3    2.60   628       n/a   1.39           0.965        8.59         4.51     169      5.08      6.16           1.53           0.877
string_concat           1.00      7.59     7.50   7.59     8.76    n/a   1.30           1.24         5.10         2.69      17.6    3.09     18.9            0.961          0.847
string_array_join       1.00      7.20     7.24   2.66     3.53    n/a   0.863          0.705        4.17         1.62       8.84   2.97      2.58           1.19           1.10
string_template         1.00      5.26     4.67   8.87    11.2     n/a   3.12           1.83         5.95         2.33      19.5    2.47      7.25           1.91           1.40
int_to_string           1.00      5.85     5.94   2.15     6.38    n/a   1.49           0.941        4.56         1.83       7.67   1.75      3.20           1.00           0.274
int_toString            1.00      7.46     7.37   1.97     5.95    n/a   1.48           0.760        6.06         1.54       7.94   1.80      7.25           0.943          0.300
float_to_string         1.00      3.52     3.61   2.06     1.95    n/a   0.781          0.812        5.16         1.14       6.99   3.16      3.19           0.966          0.00251
float_toString          1.00      3.25     3.19   1.76     2.28    n/a   0.834          0.593        4.70         0.848      5.97   2.42      4.11           0.981          0.683
float_toFixed           1.00      8.53     8.34   2.14     2.37    n/a   1.04           0.875        2.77         1.07       3.81   1.05      3.53           1.29           0.975
float_toPrecision       1.00      3.12     3.17   7.79     2.96    n/a   1.04           0.878        2.92         1.26       4.07   1.23      3.81           0.948          0.678
float_toExponential     1.00      3.10     2.99   6.76     2.82    n/a   1.13           0.932        3.03         0.976      3.10   0.946     3.88           0.757          0.523
string_to_int           1.00     10.1     11.7    5.03     5.48    n/a   1.37           0.138       11.9          4.75      16.2    5.90      5.94           1.42           0.348
string_to_float         1.00      9.96    10.4    4.23     5.89    n/a   1.46           0.295       13.0          7.66      15.0    5.99      6.72           2.52           1.70
bigint32_arith          1.00     23.7     24.5   15.6     23.1     n/a   1.00           0.206        9.60         4.69      14.9    2.64     14.3            2.82           0.407
bigint64_arith          1.00     21.5     24.0   13.7     21.3     n/a   1.00           0.219       11.4          6.08      24.4    3.55     13.6            3.07           2.04
bigint256_arith         1.00      3.19     3.30   2.11     3.10    n/a   1.23           0.974        2.71         1.80       4.93   1.07      3.22           0.672          0.412
Geomean                 1.00     11.4     11.9    2.45     9.52    n/a   0.969          0.517        5.49         1.48      12.9    2.17      8.11           1.45           0.253
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.13      39.5       39.6      4.42      20.6   n/a      1.17           1.39        13.7          2.31     20.5       4.08     26.3             5.80           0.538
empty_down_loop         ns      2.16      39.4       39.0      4.47      24.2   n/a      1.26           1.62        14.6          2.43     20.6       4.19     25.7             4.95           0.537
empty_down_loop2        ns      2.21      45.6       46.9      4.35      24.4   n/a      4.36           0.543       16.0          3.68     34.3       5.47     25.2             6.32           0.550
empty_do_loop           ns      2.22      43.5       44.2      4.59      26.6   n/a      1.11           1.38        13.3          2.32     20.1       5.37     16.5             4.84           0.535
date_now                ns     39.9      121        118       35.7       84.0   n/a     39.2           36.0         78.8         40.0     150        23.0     158              29.6           25.1
date_parse              µs      1.48       3.21       3.35     2.19        n/a  n/a      1.74           1.74         8.15         1.68      8.58      2.87      3.54            4.00           3.81
prop_read               ns     12.3      184        185       17.7      126     n/a      9.62           3.01        63.6         12.2     121        26.7     120              21.7            1.11
prop_write              ns      8.80     110        141        9.92      98.5   n/a      6.24           1.93        50.3          9.02     97.1      16.7     108              16.6            0.543
prop_update             ns     13.8      226        268       29.4      186     n/a      7.11           1.58        85.9         18.9     208        27.5     182              38.8            1.62
prop_create             ns    242       2479       2432      560       3276     n/a    448            299         1190          370      2737       560       818             222             84.4
prop_clone              ns    134       3473       3419      179       1416     n/a     93.2          102         1393          379      2262       762      5078              26.4           20.4
prop_delete             ns    560       5910       5558     1128       7016     n/a    629            639         2272          881      3623      1118      7194             494            401
array_read              ns     26.0      390        394       56.8      233     n/a     22.2            7.52       139           25.2     289        61.0     312              71.8            5.48
array_write             ns     19.3      221        226       24.2      216     n/a     13.9            7.23       114           21.6     614        31.8     264              62.1            1.35
array_update            ns     28.4      479        488       79.1      328     n/a     15.9           12.3        169           55.4     597        62.7     591             127              3.37
array_prop_create       µs      6.53     102        113       21.6       45.8   n/a      7.80           4.44        25.9          8.22     90.5      11.8      52.5            13.5            1.85
array_slice             ns    549      34838      34924     2194       9929     n/a   1820           1829        21191         1246     27871     10134       628             120             87.5
array_length_read       ns     10.3      159        177       17.7      100     n/a      9.18           3.05        68.7         11.6     116        26.2     114              20.5            2.79
array_length_decr       µs      7.04     101        105       57.2       57.1   n/a      6.77           4.55        60.6         14.3      83.4      21.0      65.0            25.5           17.1
array_hole_length_decr  µs     12.7      116        126       58.6      101     n/a      6.62           4.58        86.4         44.8     138        45.0      66.4            25.1           17.9
array_push              µs      8.54      81.8       99.5     12.8       69.0   n/a      5.82           1.74        37.6          6.86     64.4      11.2      55.9             7.54           0.925
array_pop               µs      6.85      66.7       70.9     28.0       78.3   n/a      5.21           2.25        70.0         15.5      72.4      20.0      61.7             8.21           1.18
typed_array_read        ns     47.2      390        404       77.3      273     n/a     39.8            7.48       156           60.8     283        63.3     358              76.8            5.60
typed_array_write       ns     26.9      251        384       93.7      473     n/a     25.8            9.08       143           49.1     642        55.5     363              67.8            1.35
arguments_read          ns    154       3447       3569      204       1757     n/a    165             19.5        857          128          n/a    275      1060             209             29.1
arguments_strict_read   ns    150       3285       3293      202       1756     n/a    170             19.4        560          127          n/a    232      1073             190             26.7
global_read             ns     10.8      163        170       17.8       79.8   n/a      9.93           3.01        46.0          8.91    103        26.8     116              16.1            0.687
global_write            ns      6.61     231        239       15.7      126     n/a      7.13           5.50        49.1          6.75    139        14.4     130              15.3            0.820
global_write_strict     ns      6.56     300        280       15.5      125     n/a      6.86           5.47        49.0          6.65    136        14.2     128              15.1            0.815
local_destruct          ns     80.0      551        755      114       1878     n/a     91.5           64.1        572          130      3799       189      3834             188              7.30
global_destruct         ns     97.7      826       1056      102       1896     n/a     82.5           74.9        510          119      1284       168      3934             190             13.1
global_destruct_strict  ns     98.0     1018       1273      101       1907     n/a     83.0           76.5        513          121      1312       168      3915             191             13.2
global_func_call        ns     21.7      293        286       66.8      235     n/a     17.3            3.03       174           27.5     223        58.0     262              64.0            0.466
func_call               ns     23.7      244        237       61.5      226     n/a     14.5            3.04       172           25.9     178        56.9     214              66.1            0.491
func_closure_call       ns     23.9      246        242       71.4      284     n/a     17.4           19.5        173           30.3     189        61.8     250              62.5            9.47
int_arith               µs      3.48      71.3       79.3      7.79      34.8   n/a      3.84           1.41        27.5          3.99     41.1       9.18     41.6             9.22           0.339
float_arith             µs      5.91     114        131        9.28      43.9   n/a      4.09           1.47        30.9          6.24     57.4      12.2      58.0            16.6            0.724
map_set_string          µs    108        384        395       92.9      491     n/a     96.8           61.8        382          140       465       133       439              54.8           20.0
map_set_int             µs     75.1      240        255       70.1      389     n/a     60.8           47.4        220           66.0    4584        77.3     305              54.3           13.4
map_set_bigint          µs    101        383        388      134           n/a  n/a     82.2           53.4        310           83.4    8805        84.6     454             108             73.4
map_delete              µs    130        429        434       99.1      641     n/a    111             74.0        380          158          n/a    128       475              57.6           24.1
weak_map_set            µs     61.0   203894     156982     2237        184     n/a     62.0           82.8        138           55.4        n/a     45.5     224              41.5           17.9
weak_map_delete         µs    110      26118       7809      124        512     n/a    162            132          302           88.7        n/a    110       462              80.1           35.2
array_for               ns    550       6302       7016      833       4103     n/a    438            135         2852          551      4790      1351      5321            1243             97.2
array_for_in            ns    941      20403      22157     3357       9109     n/a    814            727         8055         3095     11996      3368      6279            1394           1204
array_for_of            ns    346       4414       6045      835       5156     n/a    372            266         4227          826      4805      1341     52587            2323            252
math_min                µs     14.7       95.7      108       24.7       75.8   n/a     14.0            1.47        67.5         16.5      85.9      16.1     121              17.5            0.275
regexp_ascii            µs    101        807        828      161        401     n/a     95.7           59.4        253          138      1012       110       419              48.4           26.3
regexp_utf16            µs    108        831        858      196        390     n/a    115             77.1        255          162      1075       128       389              42.2           26.4
regexp_replace          µs    125        809        831      274        467     n/a    146             96.2        432          244      4968       602      1868              77.6           61.3
string_length           ns     11.7      223        325       18.4      107     n/a      8.41           2.94        80.3          9.75    109        26.4     115              25.5            2.74
string_build1           µs      6.00      62.7       70.1     26.2      105     n/a      5.88           5.00        31.5          9.71    111        12.0      51.4            10.9            2.23
string_build1x          µs      6.12      63.5       72.0     26.6      105     n/a      5.80           5.06        31.5          9.28    107        12.2      47.8            10.6            2.27
string_build2c          µs      6.42      62.7       70.2     26.3      152     n/a      5.91           5.89        31.5          9.76    128        17.5      51.9            11.0            2.21
string_build2           µs      5.89      62.5       70.6     27.6      142     n/a      5.96           5.16        62.1         11.4     117        38.6      49.9            10.9            2.24
string_build3           µs      6.86      73.8       81.0     21.7      107     n/a     11.0            8.97        57.7         25.9     123        26.9      49.4            11.9            2.20
string_build4           µs     26.3       70.5       80.0     30.5      122     n/a     25.1            5.02        64.2         34.5     121        38.8      57.2            11.1            2.23
string_build_large1     µs    145       1287       1450      509     101433     n/a    132            148         1409          195     26438       713      1049             218            146
string_build_large2     µs    164       1530       1684      429     102760     n/a    227            158         1404          738     27835       831      1007             258            144
string_concat           ns    197       1510       1502     1484       1709     n/a    257            243         1001          534      3459       611      3706             188            170
string_array_join       ns    199       1434       1429      529        700     n/a    172            140          831          320      1761       592       508             233            218
string_template         ns    141        873        660     1120       1427     n/a    394            231          782          299      2755       348       990             267            197
int_to_string           ns     35.9      212        217       76.6      245     n/a     55.8           33.8        164           66.8     278        64.8     122              36.1           10.2
int_toString            ns     48.0      356        357       93.6      277     n/a     68.9           35.4        283           72.7     371        84.0     351              45.7           14.7
float_to_string         ns    128        445        457      262        248     n/a    101            109          674          146       934       409       415             128              0.342
float_toString          ns    169        530        539      297        364     n/a    121            104          794          147      1042       421       653             134             95.9
float_toFixed           ns    185       1540       1590      396        434     n/a    192            162          503          196       712       190       642             234            179
float_toPrecision       ns    187        578        571     1454        536     n/a    187            164          545          227       740       221       699             172            122
float_toExponential     ns    245        779        574     1656        648     n/a    256            241          717          239       759       232       727             186            128
string_to_int           ns     10.6      106        124       51.3       56.0   n/a     14.3            1.44       120           49.1     164        62.3      59.6            14.9            3.67
string_to_float         ns     11.8      118        123       50.1       69.4   n/a     17.4            3.51       154           90.7     176        69.3      79.9            29.3           20.6
bigint32_arith          µs      6.78     158        166      105        155     n/a      6.92           1.41        65.9         33.2     109        17.9      97.1            19.1            2.72
bigint64_arith          µs      7.63     164        173      105        161     n/a      7.52           1.63        85.4         44.4     186        27.0     102              22.2           15.6
bigint256_arith         µs     54.7      175        181      115        170     n/a     66.9           54.6        148           98.4     267        60.0     179              36.9           22.6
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
| date | 2026-12-23T14:45:03+09:00 | 2026-12-23T14:57:06+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.7.0-alpha.0.20261223053246-e1a1876703d9 | v0.7.0-alpha.0.20261223053246-e1a1876703d9 |
| github.com/dop251/goja | v0.0.0-20261218234239-9cb56fad7b37 | v0.0.0-20261218234239-9cb56fad7b37 |
| github.com/grafana/sobek | v0.0.0-20261214135830-32fe722227d3 | v0.0.0-20261214135830-32fe722227d3 |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.48.0 | v0.48.0 |
| modernc.org/quickjs | v0.28.0 | v0.28.0 |
| github.com/liustack/beastjs | v0.36.0 | v0.36.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/goccy/go-spidermonkey | v0.5.0 | v0.5.0 |
| github.com/tommie/v8go | v0.46.0 | v0.46.0 |
| rounds | 3 | 3 |
| benchtime | 1s | 200ms |
| load-start | 4.30 4.69 4.91 | 4.36 4.23 4.40 |
| load-end | 4.36 4.23 4.40 | 6.03 5.47 5.33 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
