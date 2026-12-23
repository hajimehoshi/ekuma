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
Richards      1.00    5.36   6.45  1.16    6.29     36.9   1.02           0.190        3.58         1.04      5.36  1.62     5.57             1.19           0.0459
DeltaBlue     1.00    6.65   8.32  1.75    8.11     62.7   1.27           0.168        5.41         1.84      7.87  2.42     8.04             1.74           0.0217
Encrypt       1.00   11.3   13.8   1.70    6.37     56.3   0.997          0.215        3.71         1.22       n/a  2.21     5.92             1.81           0.0423
Decrypt       1.00   11.8   14.8   1.76    7.32     60.1   1.07           0.228        3.92         1.32       n/a  2.22     6.22             1.98           0.0423
RayTrace      1.00   11.9   15.0   1.60   10.8      47.1   1.20           0.334        5.84         1.59     12.4   2.45     7.20             1.38           0.0424
Earley        1.00    6.15   7.19  1.18    5.32     41.3   1.00           0.620        3.87         1.58       n/a  2.03     3.81             0.809          0.0505
Boyer         1.00    7.39   9.61  1.23    7.18     51.8   0.865          0.418        3.98         1.05       n/a  1.89     4.98             1.08           0.0684
RegExp        1.00   14.4   14.4   1.41    8.06       n/a  0.961          0.330       11.8          1.67     37.6   9.38     8.42             0.785          0.293
Splay         1.00    4.08   6.11  1.07    4.54     31.4   1.01           0.600        2.96         0.951     5.50  1.50     4.32             0.816          0.232
NavierStokes  1.00   15.0   19.0   1.41    7.45     79.5   1.03           0.251        4.89         1.33     12.6   2.31     9.01             2.51           0.156
Geomean       1.00    8.62  10.7   1.40    6.96     50.1   1.04           0.304        4.61         1.33     10.5   2.38     6.12             1.31           0.0699
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.41     7.54     9.24    1.73     8.83      51.9     1.43           0.248        4.82         1.46      7.53     2.27     7.94            1.69           0.0643
DeltaBlue     ms      1.71    11.3     14.2     2.97    13.8      108       2.18           0.289        9.25         3.15     13.5      4.13    13.8             2.96           0.0371
Encrypt       ms      1.72    19.5     23.8     2.91    11.0       97.1     1.72           0.373        6.54         2.16       n/a     3.75    10.2             3.16           0.0730
Decrypt       ms     30.7    360      454      53.7    225       1845      32.9            6.95       119           40.3        n/a    68.8    191              60.9            1.30
RayTrace      ms      8.38   100      125      13.4     90.2      398      10.0            2.79        48.7         13.4     103       20.6     60.4            11.6            0.356
Earley        ms      1.88    11.6     13.5     2.28    10.2       77.9     1.89           1.17         7.30         3.02       n/a     3.91     7.47            1.52           0.0960
Boyer         ms     28.8    213      282      35.9    204       1517      24.9           12.0        113           30.1        n/a    54.6    144              30.3            1.95
RegExp        ms     14.8    207      211      20.7    120           n/a   14.5            4.78       175           25.6     557      139      123              11.7            4.34
Splay         µs    692     2818     4227     742     3140      21771     696            415         2046          658      3803     1038     2984             565            161
NavierStokes  ms     18.8    279      357      26.5    139       1479      19.4            4.72        90.9         24.8     236       43.3    168              46.9            2.90
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     18.4     18.7    2.05     9.48    n/a   0.538          0.639        6.36         1.10       9.45   1.88     11.7            2.62           0.250
empty_down_loop         1.00     17.9     18.0    2.05    11.1     n/a   0.518          0.642        6.20         1.05       9.27   1.89     11.6            2.23           0.248
empty_down_loop2        1.00     21.0     21.2    1.97    10.9     n/a   1.96           0.244        7.17         1.64      15.0    2.46     11.7            2.79           0.246
empty_do_loop           1.00     20.2     20.3    2.04    12.1     n/a   0.493          0.645        6.27         1.06       9.32   2.49      7.83           2.25           0.250
date_now                1.00      2.86     2.88   0.862    1.92    n/a   0.911          0.856        1.97         0.953      3.54   0.557     3.81           0.724          0.597
date_parse              1.00      2.21     2.23   1.43      n/a    n/a   1.02           1.01         5.11         1.02       5.69   1.97      2.29           2.72           2.62
prop_read               1.00     15.9     16.3    1.54    10.9     n/a   0.713          0.226        4.64         0.867      8.96   2.01      8.64           1.55           0.0948
prop_write              1.00     16.3     22.6    1.40    14.6     n/a   0.917          0.293        7.09         1.33      14.1    2.44     15.8            2.40           0.0802
prop_update             1.00     32.8     38.9    4.10    25.1     n/a   1.04           0.231       12.4          2.73      29.9    3.87     25.8            5.50           0.231
prop_create             1.00     13.1     10.5    2.23    13.0     n/a   2.01           1.62         4.94         1.50      11.4    2.28      3.37           0.921          0.344
prop_clone              1.00     35.2     34.7    1.78    14.1     n/a   0.989          1.02        13.8          3.80      25.5    7.89     51.7            0.263          0.202
prop_delete             1.00      9.01     8.66   1.81    11.4     n/a   1.05           1.03         3.79         1.46       5.95   1.85     12.2            0.843          0.685
array_read              1.00     14.5     15.2    2.17     8.90    n/a   0.858          0.275        5.30         0.976     11.0    2.34     11.9            2.95           0.191
array_write             1.00     13.5     13.9    1.45    12.9     n/a   0.830          0.428        6.80         1.33      36.9    1.91     15.5            3.74           0.0809
array_update            1.00     31.5     32.5    5.18    20.5     n/a   1.03           0.783       11.0          3.97      38.2    4.01     37.7            8.22           0.207
array_prop_create       1.00     14.5     17.9    3.37     7.00    n/a   1.19           0.697        4.04         1.27      14.2    1.93      7.98           2.10           0.285
array_slice             1.00     66.1     65.7    4.16    18.9     n/a   3.44           3.46        40.2          2.33      50.2   19.4       1.21           0.214          0.160
array_length_read       1.00     15.3     17.5    1.69     9.80    n/a   0.874          0.288        6.54         1.11      11.2    2.57     11.2            2.00           0.279
array_length_decr       1.00     14.3     15.1    8.13     8.11    n/a   0.941          0.652        8.52         2.08      12.0    2.96      9.24           3.54           2.42
array_hole_length_decr  1.00      9.31    10.2    4.65     8.02    n/a   0.542          0.370        6.97         3.59      11.1    3.63      5.48           2.01           1.39
array_push              1.00      9.35    12.0    1.43     7.72    n/a   0.678          0.195        4.41         0.977      7.74   1.58      7.83           1.05           0.128
array_pop               1.00     11.5     12.5    4.93    13.8     n/a   0.905          0.369       11.2          2.40      10.6    3.15      9.82           1.29           0.202
typed_array_read        1.00      7.99     8.50   1.60     5.69    n/a   0.816          0.154        3.34         1.35       6.01   1.35      7.59           1.67           0.129
typed_array_write       1.00      9.39    15.1    3.56    17.7     n/a   1.00           0.356        5.48         1.85      23.1    2.04     13.9            2.51           0.0501
arguments_read          1.00     27.4     28.3    1.35    14.1     n/a   1.14           0.125        5.49         0.819       n/a   1.79      7.02           1.26           0.169
arguments_strict_read   1.00     21.1     22.1    1.35    11.2     n/a   1.11           0.128        4.14         0.941       n/a   1.52      6.86           1.24           0.163
global_read             1.00     15.1     16.9    1.71     7.34    n/a   0.894          0.274        4.24         0.872      9.53   2.42     11.2            1.66           0.0644
global_write            1.00     37.0     35.0    2.39    19.5     n/a   1.21           0.870        8.82         1.02      21.2    2.18     19.7            2.34           0.122
global_write_strict     1.00     43.0     42.9    2.40    18.6     n/a   1.04           0.817        7.43         1.03      22.0    2.24     19.6            2.32           0.123
local_destruct          1.00      6.81     9.86   1.42    24.2     n/a   1.16           0.815        7.29         1.67      47.0    2.33     46.7            2.38           0.0909
global_destruct         1.00      8.32    10.6    1.03    20.0     n/a   0.845          0.757        5.13         1.20      13.2    1.68     38.6            1.90           0.130
global_destruct_strict  1.00     10.0     12.5    1.00    19.3     n/a   0.823          0.767        5.00         1.18      12.6    1.67     39.1            1.93           0.129
global_func_call        1.00     17.8     18.0    4.04    14.4     n/a   1.04           0.184       10.7          1.64      13.6    3.53     15.9            3.91           0.0266
func_call               1.00     14.4     13.8    3.55    13.2     n/a   0.837          0.195       10.1          1.51      10.3    3.30     12.1            3.60           0.0297
func_closure_call       1.00     17.2     17.6    5.22    19.7     n/a   1.05           1.17        12.6          1.89      11.4    3.84     18.1            3.82           0.300
int_arith               1.00     20.3     23.1    2.27     9.96    n/a   1.09           0.425        7.88         1.20      12.0    2.72     12.1            2.72           0.327
float_arith             1.00     28.6     32.9    2.30    10.8     n/a   1.05           0.379        8.74         1.71      15.5    3.09     15.0            4.05           0.178
map_set_string          1.00      4.29     4.40   1.07     5.52    n/a   1.09           0.714        4.31         1.56       5.17   1.44      4.93           0.617          0.223
map_set_int             1.00      3.66     3.96   1.07     5.90    n/a   0.921          0.709        3.38         1.04      69.1    1.17      4.65           0.849          0.204
map_set_bigint          1.00      4.53     4.67   1.61      n/a    n/a   0.964          0.638        3.58         0.938    104      0.979     5.46           1.25           0.841
map_delete              1.00      3.82     4.07   0.944    6.21    n/a   1.04           0.680        3.45         1.43        n/a   1.17      4.24           0.525          0.220
weak_map_set            1.00   2390     2479     36.5      2.96    n/a   0.933          1.27         2.27         0.902       n/a   0.759     3.49           0.658          0.295
weak_map_delete         1.00    245       66.7    1.09     4.87    n/a   1.47           1.21         2.66         0.802       n/a   0.949     4.01           0.721          0.305
array_for               1.00     11.4     13.9    1.61     7.84    n/a   0.822          0.257        5.39         0.905      9.30   2.10     10.2            2.41           0.185
array_for_in            1.00     21.4     20.5    3.54     8.38    n/a   0.730          0.654        7.26         2.42      10.9    3.06      6.64           1.46           1.26
array_for_of            1.00     12.6     17.8    2.44    15.3     n/a   1.23           0.769       12.0          2.44      13.5    3.89    152              6.76           0.728
math_min                1.00      6.74     7.64   1.67     5.33    n/a   0.944          0.0994       4.52         1.08       5.77   1.10      8.25           1.18           0.0217
regexp_ascii            1.00      8.42     8.92   1.67     4.52    n/a   1.06           0.662        2.63         1.42      10.4    1.13      4.07           0.427          0.272
regexp_utf16            1.00      7.86     8.31   1.85     3.77    n/a   1.09           0.737        2.42         1.57      10.0    1.22      3.79           0.398          0.249
regexp_replace          1.00      6.43     6.96   2.13     3.66    n/a   1.18           0.780        3.59         2.01      39.0    4.68     14.6            0.599          0.479
string_length           1.00     18.7     28.3    1.54     9.17    n/a   0.729          0.250        6.94         0.842      9.50   2.32      9.80           2.22           0.250
string_build1           1.00     10.4     11.8    4.40    17.2     n/a   0.976          0.918        5.36         1.57      17.4    1.83      8.01           1.76           0.356
string_build1x          1.00     10.5     12.0    4.42    17.9     n/a   0.972          0.893        4.92         1.56      17.6    1.85      7.74           1.81           0.359
string_build2c          1.00      9.82    11.0    4.12    24.9     n/a   0.933          0.939        4.92         1.51      19.0    2.11      7.71           1.69           0.342
string_build2           1.00     10.6     12.0    4.27    17.3     n/a   0.944          0.820       10.1          1.93      20.6    6.41      8.84           1.86           0.373
string_build3           1.00     10.4     11.9    3.12    15.4     n/a   1.58           1.29         8.21         3.68      16.4    3.82      6.96           1.70           0.323
string_build4           1.00      2.64     2.95   1.07     4.47    n/a   0.935          0.198        2.44         1.45       5.04   1.45      2.13           0.417          0.0843
string_build_large1     1.00      7.90     8.99   3.09   661       n/a   0.847          0.971        8.69         1.12     159      4.46      7.21           1.54           1.04
string_build_large2     1.00      9.38    10.3    2.53   604       n/a   1.38           0.962        9.11         4.82     168      4.26      5.76           1.52           0.888
string_concat           1.00      7.59     7.50   7.49     8.21    n/a   1.28           1.23         4.99         2.67      17.3    2.99     18.4            0.919          0.826
string_array_join       1.00      6.87     6.74   2.54     3.42    n/a   0.858          0.721        4.46         1.62       8.92   3.02      2.61           1.15           1.10
string_template         1.00      5.25     5.33   9.34    11.8     n/a   3.22           1.79         5.77         2.33      21.5    2.72      7.60           2.07           1.32
int_to_string           1.00      5.94     6.22   2.11     5.79    n/a   1.58           0.944        4.74         1.94       7.75   1.75      3.19           0.992          0.289
int_toString            1.00      7.89     7.54   1.90     5.36    n/a   1.38           0.692        5.64         1.43       7.71   1.68      7.00           0.868          0.300
float_to_string         1.00      4.27     4.30   2.21     2.42    n/a   0.945          0.986        6.20         1.40       8.35   3.86      3.76           1.18           0.00306
float_toString          1.00      3.86     3.86   2.04     2.58    n/a   0.954          0.891        6.71         1.24       8.71   3.50      5.38           1.10           0.768
float_toFixed           1.00      8.04     8.05   2.12     2.33    n/a   1.02           0.895        2.64         1.05       3.71   1.06      3.49           1.25           0.965
float_toPrecision       1.00      3.16     3.11   7.78     2.97    n/a   1.02           0.842        2.87         1.25       3.92   1.18      3.77           0.932          0.674
float_toExponential     1.00      3.05     3.07   8.14     3.04    n/a   1.14           0.925        3.00         1.28       4.11   1.24      3.95           0.998          0.678
string_to_int           1.00      9.63    12.8    5.42     5.78    n/a   1.45           0.145       12.0          4.96      16.6    5.98      6.03           1.45           0.368
string_to_float         1.00     10.1     11.0    4.47     6.28    n/a   1.55           0.308       13.8          8.38      15.9    6.37      6.78           2.54           1.67
bigint32_arith          1.00     24.5     27.4   16.5     26.1     n/a   1.10           0.220       10.1          4.96      17.7    2.80     15.1            2.97           3.22
bigint64_arith          1.00     22.9     24.0   14.7     22.6     n/a   1.05           0.226       12.0          6.72      24.9    3.70     14.2            3.21           2.91
bigint256_arith         1.00      3.09     3.23   2.04     3.04    n/a   1.18           1.05         2.66         1.73       5.20   1.05      3.25           0.717          0.406
Geomean                 1.00     12.1     12.8    2.60    10.1     n/a   1.03           0.552        5.85         1.59      13.8    2.30      8.64           1.54           0.281
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.14      39.6       39.8      4.38      20.2   n/a      1.16           1.38        13.6          2.35     20.2       4.01     25.0             5.60          0.538
empty_down_loop         ns      2.15      38.5       38.9      4.39      24.1   n/a      1.12           1.39        13.3          2.26     20.0       4.04     24.8             4.81          0.535
empty_down_loop2        ns      2.19      45.6       46.3      4.28      23.8   n/a      4.25           0.532       15.7          3.58     32.5       5.30     25.6             6.04          0.532
empty_do_loop           ns      2.14      43.2       43.5      4.37      25.8   n/a      1.06           1.38        13.4          2.27     19.9       5.32     16.8             4.82          0.532
date_now                ns     40.6      116        117       35.0       78.0   n/a     37.4           35.1         80.4         39.1     144        22.5     154              29.4          24.1
date_parse              µs      1.47       3.17       3.26     2.18        n/a  n/a      1.48           1.49         7.55         1.50      8.26      2.82      3.41            3.89          3.74
prop_read               ns     13.2      210        195       18.6      128     n/a      9.64           3.01        62.1         11.4     121        26.9     115              20.6           1.25
prop_write              ns      6.65     109        150        9.52      97.3   n/a      6.17           2.03        47.5          8.82     95.5      16.5     106              16.1           0.532
prop_update             ns      6.92     225        270       28.6      174     n/a      7.14           1.58        85.8         18.6     206        26.8     179              37.4           1.61
prop_create             ns    240       3145       2516      545       3278     n/a    482            389         1240          362      2722       558       807             222            89.1
prop_clone              ns     99.8     3495       3446      176       1413     n/a     98.7          103         1387          379      2557       784      5160              26.2          20.2
prop_delete             ns    595       5264       5080     1087       6722     n/a    613            611         2218          869      3546      1096      7471             498           411
array_read              ns     25.8      374        392       56.0      229     n/a     22.0            7.09       137           25.2     283        60.4     307              75.8           4.91
array_write             ns     16.4      221        228       23.7      211     n/a     13.6            7.01       112           21.9     605        31.3     254              61.2           1.33
array_update            ns     15.1      477        494       78.5      312     n/a     15.7           11.9        168           60.8     582        62.3     572             129             3.14
array_prop_create       µs      6.41      97.3      115       21.6       44.8   n/a      8.26           4.45        26.1          8.23     91.7      12.4      51.6            13.6           1.83
array_slice             ns    520      34334      34068     2149       9788     n/a   1787           1796        20760         1209     26033     10038       630             111            82.6
array_length_read       ns     10.4      156        181       17.5      100     n/a      9.08           3.00        69.2         11.8     114        26.4     113              20.2           2.90
array_length_decr       µs      7.00     100        106       57.0       56.8   n/a      6.62           4.60        59.6         14.7      84.2      20.7      64.9            24.8          17.0
array_hole_length_decr  µs     12.2      115        126       56.9       99.0   n/a      6.64           4.53        85.9         43.8     136        44.4      66.8            24.8          17.0
array_push              µs      8.48      79.3      101       12.6       65.6   n/a      5.76           1.65        37.3          6.82     63.7      13.5      68.8             7.96          1.08
array_pop               µs      6.21      68.0       73.4     28.8       80.4   n/a      5.08           2.22        68.1         14.7      66.0      19.7      60.6             8.15          1.20
typed_array_read        ns     47.6      380        406       76.2      272     n/a     38.5            7.42       163           63.2     336        63.8     362              79.5           7.23
typed_array_write       ns     26.5      250        400       94.6      469     n/a     26.4            9.45       146           49.7     613        55.0     368              66.6           1.32
arguments_read          ns    162       4272       4285      219       2141     n/a    187             20.3        854          128          n/a    288      1110             204            27.7
arguments_strict_read   ns    151       3201       3346      209       1686     n/a    169             19.4        627          142          n/a    232      1063             189            26.3
global_read             ns     10.8      164        183       18.4       85.0   n/a      9.61           2.98        46.8          9.38    103        26.1     129              18.6           0.697
global_write            ns      6.51     241        226       15.5      127     n/a      7.79           5.88        56.9          7.02    144        14.2     127              15.1           0.796
global_write_strict     ns      6.81     298        290       15.7      123     n/a      7.07           5.56        50.4          6.90    143        14.7     133              15.8           0.805
local_destruct          ns     80.7      554        798      112       1944     n/a     91.3           64.8        595          135      3804       188      3838             187             7.18
global_destruct         ns    101        818       1055      101       2042     n/a     85.2           76.2        512          121      1331       168      3892             189            13.0
global_destruct_strict  ns    104       1087       1268      102       1952     n/a     83.3           77.7        507          120      1305       187      3971             198            14.5
global_func_call        ns     16.7      300        301       67.4      237     n/a     17.6            3.05       177           27.5     229        58.8     264              65.6           0.503
func_call               ns     17.3      257        250       62.8      232     n/a     15.6            3.38       176           27.6     201        66.2     221              71.1           0.514
func_closure_call       ns     16.3      257        254       77.0      292     n/a     17.7           20.8        179           32.9     192        65.3     257              66.2           5.41
int_arith               µs      3.50      71.2       79.9      8.13      35.2   n/a      3.82           1.49        27.6          4.20     41.5       9.42     41.5             9.55          1.16
float_arith             µs      4.04     115        133        9.38      43.4   n/a      4.35           1.53        36.1          7.06     64.2      12.5      60.5            16.7           0.733
map_set_string          µs     91.6      384        392       95.0      492     n/a     97.5           65.4        388          141       470       133       449              55.0          19.9
map_set_int             µs     66.2      242        260       69.6      391     n/a     61.0           47.2        222           67.0    4616        77.4     305              54.7          13.5
map_set_bigint          µs     88.8      408        421      145           n/a  n/a     84.1           56.6        318           84.0    8748        83.1     469             111            74.7
map_delete              µs    109        415        442      103        677     n/a    117             74.1        385          157          n/a    127       482              57.3          24.5
weak_map_set            µs     61.6   143130     156168     2247        185     n/a     58.8           76.3        139           55.7        n/a     47.2     211              40.8          18.3
weak_map_delete         µs    112      27532       7462      123        559     n/a    165            136          304           91.4        n/a    106       450              83.1          35.9
array_for               ns    516       5920       7147      828       4025     n/a    422            133         2787          464      4799      1076      5272            1243            94.9
array_for_in            µs      1.09      21.4       22.4      3.37       9.15  n/a      0.797          0.715        7.93         2.67     12.2       3.56      7.06            1.42          1.34
array_for_of            ns    351       4389       6402      858       5297     n/a    441            276         4217          856      4754      1366     53484            2374           255
math_min                µs     14.7      104        112       24.6       76.8   n/a     13.8            1.46        65.7         15.9      85.0      16.2     121              17.3           0.319
regexp_ascii            µs     95.8      807        933      174        433     n/a    102             63.3        260          141      1016       109       390              42.0          26.1
regexp_utf16            µs    104        819        866      194        393     n/a    114             80.0        253          162      1054       130       399              41.5          26.1
regexp_replace          µs    128        819        876      272        469     n/a    145             95.0        437          245      5002       599      1843              76.7          60.3
string_length           ns     11.6      212        319       17.6      104     n/a      8.29           2.87        78.9          9.68    107        26.6     112              25.3           2.89
string_build1           µs      6.19      65.8       73.6     27.7      108     n/a      5.99           5.57        33.2         10.1     111        11.3      49.4            10.7           2.21
string_build1x          µs      6.17      63.6       72.3     27.0      107     n/a      5.86           5.25        30.9          9.48    108        11.4      48.4            10.7           2.21
string_build2c          µs      6.51      62.2       71.0     26.8      163     n/a      6.12           6.15        31.4          9.82    121        13.8      49.4            10.8           2.22
string_build2           µs      6.11      64.8       73.4     26.3      109     n/a      5.88           5.01        62.0         11.3     121        37.7      51.9            10.9           2.22
string_build3           µs      6.92      72.0       82.2     21.4      106     n/a     10.9            8.90        56.8         25.5     114        26.2      47.5            11.6           2.23
string_build4           µs     26.1       69.5       77.0     28.1      116     n/a     24.4            5.16        63.5         37.8     133        37.7      55.5            10.9           2.21
string_build_large1     µs    164       1300       1518      532     104831     n/a    129            150         1429          186     26110       698      1243             267           154
string_build_large2     µs    164       1535       1751      428     102312     n/a    226            160         1492          790     27355       712       950             250           144
string_concat           ns    199       1489       1506     1499       1662     n/a    256            249         1000          541      3482       598      3692             183           170
string_array_join       ns    207       1387       1397      521        693     n/a    173            146          900          335      1835       617       527             255           250
string_template         ns    128        678        702     1192       1505     n/a    409            224          742          297      2760       353       976             265           168
int_to_string           ns     37.5      219        226       76.4      207     n/a     56.1           34.0        194           75.7     300        65.7     120              35.3          10.4
int_toString            ns     50.0      384        418       99.4      268     n/a     69.2           34.8        282           75.6     376        83.9     346              44.2          16.3
float_to_string         ns    105        480        475      238        260     n/a    104            108          682          149       880       405       398             130             0.333
float_toString          ns    121        456        453      246        309     n/a    119            108          818          152      1050       417       632             129            90.0
float_toFixed           ns    188       1510       1578      407        438     n/a    191            168          492          195       697       199       668             236           181
float_toPrecision       ns    187        576        575     1419        542     n/a    188            156          536          231       739       221       709             171           128
float_toExponential     ns    180        552        554     1476        551     n/a    205            167          545          231       746       224       713             179           122
string_to_int           ns      9.44      90.9      121       51.2       54.8   n/a     13.8            1.38       114           48.6     156        56.2      57.9            13.9           3.46
string_to_float         ns     11.2      112        123       51.4       70.1   n/a     17.3            3.51       156           93.5     180        71.6      79.2            28.5          18.7
bigint32_arith          µs      6.50     164        179      107        169     n/a      7.06           1.43        65.8         32.3     115        18.2     101              19.5          20.9
bigint64_arith          µs      7.05     159        169      102        156     n/a      7.76           1.60        83.0         48.8     173        25.7      99.5            22.2          20.3
bigint256_arith         µs     55.6      172        180      113        169     n/a     66.3           56.6        151           97.2     289        58.6     176              40.9          21.9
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
| date | 2026-12-23T23:36:58+09:00 | 2026-12-23T23:49:02+09:00 |
| os | macOS 27.3.1 | macOS 27.3.1 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.7.0-alpha.0.20261223143002-764722e2a9c8 | v0.7.0-alpha.0.20261223143002-764722e2a9c8 |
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
| load-start | 4.43 4.69 5.67 | 3.64 4.45 4.93 |
| load-end | 3.64 4.45 4.93 | 6.21 6.00 5.87 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
