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
                                                                       go-quickjs  modernc.org/                  QuickJS  v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   go-quickjs  JIT         quickjs       BeastJS  QJS    (C)      --jitless  v8go
Richards      1.00    5.79   5.82  1.04   5.82      36.6   0.922       0.203        4.96         0.936     4.85  1.43     1.09       0.0429
DeltaBlue     1.00    4.46   4.57  1.10   4.65      39.2   0.765       0.204        5.06         0.974     4.78  1.32     0.945      0.0126
Encrypt       1.00   10.9   12.7   1.32   4.97      47.9   0.770       0.217        6.04         0.980      n/a  2.00     1.44       0.0374
Decrypt       1.00   11.7   11.6   1.30   5.00      48.7   0.776       0.213        6.18         0.994      n/a  1.65     1.43       0.0312
RayTrace      1.00    9.15  10.2   1.03   7.63      35.6   0.744       0.261        5.62         0.977     7.57  1.53     0.854      0.0282
Earley        1.00    8.31   6.99  1.05   5.05      37.6   1.13        1.26         6.46         1.77       n/a  1.68     0.667      0.0419
Boyer         1.00    8.99   9.09  1.12   6.34      53.7   0.855       0.477        7.29         0.903      n/a  1.66     0.899      0.0604
RegExp        1.00   11.7   11.7   1.21   6.47        n/a  0.758       0.594       12.1          1.32     30.9   7.55     0.640      0.237
Splay         1.00    5.26   5.29  0.882  3.55      26.1   0.822       0.625        3.41         0.706     4.11  1.17     0.656      0.116
NavierStokes  1.00   15.4   13.7   1.01   5.37      68.3   0.751       0.197        4.62         0.947     8.93  1.63     1.81       0.112
Geomean       1.00    8.57   8.57  1.10   5.38      42.2   0.822       0.342        5.86         1.02      7.64  1.81     0.981      0.0518
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                                      go-quickjs  modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      go-quickjs  JIT         quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.57     9.07     9.12    1.63     9.10      57.3     1.44        0.317        7.76         1.47      7.59     2.23    1.70       0.0672
DeltaBlue     ms      3.23    14.4     14.7     3.56    15.0      127       2.47        0.657       16.3          3.15     15.4      4.26    3.05       0.0408
Encrypt       ms      2.23    24.4     28.3     2.95    11.1      107       1.72        0.485       13.5          2.19       n/a     4.48    3.21       0.0835
Decrypt       ms     41.4    486      479      53.9    207       2017      32.1         8.83       256           41.1        n/a    68.2    59.2        1.29
RayTrace      ms     13.9    127      141      14.2    106        494      10.3         3.62        78.0         13.6     105       21.3    11.9        0.391
Earley        ms      2.33    19.3     16.3     2.44    11.7       87.5     2.62        2.93        15.0          4.11       n/a     3.91    1.55       0.0974
Boyer         ms     34.0    306      309      38.2    216       1826      29.1        16.2        248           30.7        n/a    56.3    30.6        2.05
RegExp        ms     18.6    217      218      22.5    120           n/a   14.1        11.0        226           24.5     574      140      11.9        4.40
Splay         µs    951     5001     5035     839     3377      24791     781         594         3246          672      3912     1115     624        110
NavierStokes  ms     26.4    408      363      26.6    142       1805      19.8         5.21       122           25.0     236       43.2    47.8        2.97
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                                     go-quickjs  modernc.org/                   QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  go-quickjs  JIT         quickjs       BeastJS  QJS     (C)      --jitless  v8go
empty_loop              1.00     17.0     16.8    1.86     8.51    n/a   0.489       0.553        5.87         1.03       8.52   1.71    2.35       0.223
empty_down_loop         1.00     12.4     12.9    3.56     7.72    n/a   0.894       0.449        4.44         0.757      6.02   1.19    1.48       0.159
empty_down_loop2        1.00     19.3     19.6    1.75     9.70    n/a   1.75        0.533        9.03         1.54      13.5    2.19    2.57       0.220
empty_do_loop           1.00     13.6     14.4    1.49     8.69    n/a   0.325       0.395        4.84         0.683      6.07   1.60    1.56       0.162
date_now                1.00      3.27     3.28   0.969    2.37    n/a   1.08        1.04         2.93         1.27       4.59   0.695   0.873      0.683
date_parse              1.00      2.46     2.45   1.59      n/a    n/a   2.22        2.17         7.90         1.10       6.15   2.23    2.94       2.79
prop_read               1.00     13.6     14.1    1.27     9.05    n/a   0.655       0.191        6.01         1.26       9.16   1.92    1.55       0.0794
prop_write              1.00     16.5     16.5    1.10    11.8     n/a   0.710       0.460        6.79         1.03      10.9    1.91    1.90       0.0622
prop_update             1.00     18.7     18.2    1.93    11.9     n/a   0.463       0.335        6.66         1.29      14.4    2.04    2.75       0.108
prop_create             1.00      9.13     9.76   2.07    11.1     n/a   1.70        1.17         5.96         1.25      10.3    2.07    0.894      0.327
prop_clone              1.00     28.8     29.3    1.49    11.7     n/a   0.795       0.840       20.8          2.87      16.5    5.71    0.208      0.159
prop_delete             1.00     14.0     13.9    2.81    18.6     n/a   1.63        1.51        10.7          2.12       8.88   2.90    1.26       1.02
array_read              1.00     14.6     14.5    1.96     8.72    n/a   0.803       0.275        6.30         0.871     10.1    2.15    2.63       0.167
array_write             1.00     11.2     11.2    1.25    10.7     n/a   0.698       0.385        6.72         1.05      30.7    1.57    3.07       0.0660
array_update            1.00     16.1     18.4    2.64    10.8     n/a   0.572       0.407        6.73         1.83      19.5    2.05    4.17       0.103
array_prop_create       1.00     14.7     15.5    3.00     6.30    n/a   1.08        0.826        3.48         1.12      12.0    1.59    1.80       0.254
array_slice             1.00     53.8     58.8    4.21    17.5     n/a   3.60        3.69        83.9          1.80      39.1   15.8     0.165      0.123
array_length_read       1.00     15.9     15.8    1.62     9.65    n/a   0.872       0.315        7.04         1.03       9.83   2.29    1.80       0.232
array_length_decr       1.00     16.6     16.7    8.45     8.80    n/a   1.17        0.875       17.2          1.88      12.2    3.05    3.90       2.57
array_hole_length_decr  1.00      8.22     8.24   3.80     5.95    n/a   0.430       0.367        8.96         2.48       8.14   2.72    1.53       1.03
array_push              1.00     10.1      9.76   1.45     7.60    n/a   0.765       0.348        5.48         0.787      7.06   1.23    0.824      0.104
array_pop               1.00     11.6     11.5    4.35    12.4     n/a   1.47        0.469       20.3          2.00      10.4    3.03    1.27       0.184
typed_array_read        1.00      8.60    20.4    1.88     6.04    n/a   0.887       0.233        6.86         1.25       5.88   1.28    1.76       0.0958
typed_array_write       1.00     17.2     17.1    3.84    19.5     n/a   1.24        0.400        8.93         2.28      27.7    2.38    3.02       0.0570
arguments_read          1.00     37.4     27.8    1.48    14.3     n/a   1.25        0.160       11.1          0.897       n/a   1.97    1.49       0.191
arguments_strict_read   1.00     26.4     27.5    1.60    14.0     n/a   1.25        0.164        8.27         0.992       n/a   1.73    1.51       0.194
global_read             1.00     13.8     13.8    1.50     6.75    n/a   0.839       0.243        4.85         0.801     12.0    2.32    1.39       0.0582
global_write            1.00     31.7     31.5    2.10    17.4     n/a   0.881       0.769        8.82         0.861     17.9    1.83    1.93       0.104
global_write_strict     1.00     46.7     42.6    2.09    17.0     n/a   0.921       0.798        9.37         0.888     18.6    1.92    2.10       0.112
local_destruct          1.00     10.7     10.4    1.68    29.1     n/a   1.51        1.15        15.8          1.52      46.9    2.40    2.13       0.0826
global_destruct         1.00     12.6     10.8    0.999   18.7     n/a   0.924       0.916       10.1          1.11      12.2    1.61    1.85       0.123
global_destruct_strict  1.00     12.8     12.8    1.03    19.1     n/a   0.947       0.927       10.6          1.15      12.2    1.58    1.81       0.124
global_func_call        1.00     10.2     10.2    2.30    11.1     n/a   0.687       0.207       11.8          1.05       8.67   2.00    2.17       0.0159
func_call               1.00     10.7     10.7    2.71    10.1     n/a   0.705       0.125       12.0          1.12       7.84   2.52    2.79       0.0190
func_closure_call       1.00     12.7     11.1    3.16    12.5     n/a   3.81        0.627       13.0          1.40       8.52   2.76    2.74       0.439
int_arith               1.00     14.8     14.9    1.44     6.45    n/a   0.705       0.269        5.70         0.728      7.76   1.71    1.79       0.0640
float_arith             1.00     16.4     16.2    1.15     5.36    n/a   0.499       0.175        4.17         0.728      7.10   1.52    2.11       0.0867
map_set_string          1.00      4.18     4.13   0.967    5.15    n/a   1.17        0.955        5.24         1.34       4.67   1.30    0.557      0.151
map_set_int             1.00      4.21     4.25   1.16     6.32    n/a   1.23        0.932        4.58         1.04      72.3    1.22    0.847      0.213
map_set_bigint          1.00      4.46     4.55   1.55      n/a    n/a   1.09        0.763        5.13         0.881     91.8    0.892   1.18       0.793
map_delete              1.00      3.54     3.50   0.958    5.31    n/a   1.05        0.841        4.03         1.24        n/a   1.03    0.452      0.197
weak_map_set            1.00   3425     2427     40.2      3.15    n/a   1.08        1.36         3.66         0.924       n/a   0.788   0.683      0.321
weak_map_delete         1.00     40.8     35.4    1.21     4.81    n/a   1.74        1.63         4.75         0.897       n/a   0.993   0.743      0.331
array_for               1.00     17.1     15.0    1.80     8.40    n/a   0.879       0.336        6.18         0.902      9.42   2.18    2.72       0.226
array_for_in            1.00     16.8     15.6    2.27     6.36    n/a   0.521       0.473       11.6          1.90       7.94   2.41    0.970      0.796
array_for_of            1.00     16.2     14.4    0.958    6.21    n/a   0.444       0.339       11.6          0.954      5.86   1.78    2.66       0.335
math_min                1.00      7.47     7.33   1.64     5.94    n/a   1.29        0.130        5.64         1.14       5.92   1.10    1.14       0.0188
regexp_ascii            1.00      9.72     9.39   1.82     4.74    n/a   1.09        1.06         3.70         1.43      10.4    1.13    0.473      0.296
regexp_utf16            1.00      9.05     9.04   2.04     3.87    n/a   1.21        1.18         3.56         1.53      12.2    1.24    0.456      0.300
regexp_replace          1.00      7.50     7.61   2.33     3.82    n/a   1.24        0.960        5.33         1.96      41.8    4.78    0.635      0.557
string_length           1.00     25.0     22.6    1.22     7.16    n/a   0.597       0.200        8.81         1.07       7.76   2.16    1.93       0.200
string_build1           1.00      8.68     9.32   3.30    14.3     n/a   1.71        1.72         4.29         1.08      12.4    1.36    1.23       0.340
string_build1x          1.00     10.2     10.0    3.94    16.3     n/a   3.55        1.67         4.43         1.14      14.7    1.55    1.27       0.272
string_build2c          1.00      8.60     8.64   3.28    23.4     n/a   2.10        2.78         4.25         1.09      14.8    1.63    1.24       0.258
string_build2           1.00     10.1      9.52   3.73    18.0     n/a   3.71        1.69        11.7          1.42      14.9    4.70    1.37       0.281
string_build3           1.00     10.7     10.8    2.91    15.5     n/a   3.41        2.88        12.0          3.15      14.2    3.28    1.45       0.280
string_build4           1.00      3.08     3.07   1.17     4.98    n/a   1.10        0.492        3.91         1.34       4.72   1.50    0.415      0.0860
string_build_large1     1.00     12.7     10.6    3.81   930       n/a   1.95        1.93        13.0          1.15     155      4.12    1.26       0.849
string_build_large2     1.00      8.75     8.76   2.15   641       n/a   2.69        2.23        11.5          3.42     130      3.36    1.19       0.699
string_concat           1.00      7.62     7.80   7.40     8.17    n/a   7.78        7.72        10.1          2.50      16.1    2.76    0.863      0.762
string_array_join       1.00      5.02     4.83   1.67     2.25    n/a   2.68        2.72         6.13         0.933      5.53   1.85    0.750      0.884
string_template         1.00      4.19     4.48   7.68     9.02    n/a   2.28        3.31         8.86         1.77      16.2    2.04    1.42       0.765
int_to_string           1.00      6.21     6.35   2.26     5.89    n/a   2.23        1.67         7.75         1.74       7.72   1.97    1.07       0.290
int_toString            1.00      7.31     7.25   1.97     5.56    n/a   1.61        1.30        10.1          1.44       7.44   1.71    0.945      0.330
float_to_string         1.00      3.69     2.22   1.13     1.13    n/a   0.810       0.598        3.24         0.531      3.54   1.59    0.485      0.331
float_toString          1.00      3.19     3.21   1.80     2.15    n/a   1.15        0.937        7.39         1.01       7.49   3.04    0.927      0.653
float_toFixed           1.00      6.88     6.84   1.90     1.92    n/a   0.880       0.748        3.68         0.968      3.09   0.849   1.06       0.772
float_toPrecision       1.00      2.90     3.82   9.39     3.23    n/a   1.24        0.973        4.35         1.24       3.70   1.37    0.872      0.612
float_toExponential     1.00      2.87     2.89   8.02     2.89    n/a   1.14        0.926        3.98         1.21       3.88   1.19    0.892      0.635
string_to_int           1.00     16.0     16.7    7.27     7.89    n/a   2.20        0.591       21.4          6.73      22.3    7.99    2.03       0.496
string_to_float         1.00     12.1     15.5    4.94     7.01    n/a   2.89        0.620       18.2          9.02      18.2    7.03    3.06       2.05
bigint32_arith          1.00     19.8     20.4   12.4     18.7     n/a   0.741       0.304       10.5          3.56      10.6    1.90    2.11       0.294
bigint64_arith          1.00      7.83     7.76   4.56     7.28    n/a   0.300       0.0946       4.86         1.99       7.74   1.17    0.987      0.891
bigint256_arith         1.00      3.97     3.97   2.38     4.36    n/a   1.78        1.17         4.17         1.95       5.76   1.17    0.719      0.441
Geomean                 1.00     11.5     11.4    2.33     8.99    n/a   1.16        0.679        7.36         1.34      11.6    1.96    1.31       0.246
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                                  go-quickjs  modernc.org/                     QuickJS   v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  go-quickjs  JIT         quickjs       BeastJS  QJS       (C)       --jitless  v8go
empty_loop              ns      2.40      40.7       40.2      4.46      20.4   n/a      1.17        1.33        14.1          2.48     20.4       4.09     5.63      0.533
empty_down_loop         ns      3.46      43.0       44.5     12.3       26.7   n/a      3.09        1.55        15.4          2.62     20.8       4.11     5.12      0.549
empty_down_loop2        ns      2.47      47.6       48.4      4.31      23.9   n/a      4.31        1.31        22.3          3.80     33.3       5.40     6.35      0.543
empty_do_loop           ns      3.33      45.3       48.0      4.97      28.9   n/a      1.08        1.31        16.1          2.28     20.2       5.33     5.19      0.539
date_now                ns     36.1      118        118       35.0       85.5   n/a     39.0        37.7        106           45.8     166        25.1     31.5      24.7
date_parse              µs      1.36       3.33       3.32     2.15        n/a  n/a      3.02        2.95        10.7          1.50      8.35      3.03     3.99      3.79
prop_read               ns     14.3      195        203       18.3      130     n/a      9.40        2.74        86.2         18.0     131        27.5     22.2       1.14
prop_write              ns      8.71     143        143        9.57     103     n/a      6.19        4.01        59.2          9.01     95.3      16.6     16.5       0.542
prop_update             ns     15.0      280        273       29.0      179     n/a      6.95        5.04       100           19.4     216        30.7     41.4       1.62
prop_create             ns    281       2564       2742      581       3129     n/a    477         329         1673          351      2901       582      251        91.8
prop_clone              ns    135       3894       3971      201       1590     n/a    108         114         2810          389      2230       774       28.1      21.5
prop_delete             ns    405       5680       5644     1138       7539     n/a    659         611         4335          860      3593      1174      511       412
array_read              ns     28.4      414        411       55.8      248     n/a     22.8         7.83       179           24.8     288        61.1     74.6       4.76
array_write             ns     20.3      228        228       25.4      218     n/a     14.2         7.82       137           21.4     624        31.8     62.4       1.34
array_update            ns     30.4      492        559       80.4      330     n/a     17.4        12.4        205           55.9     594        62.5    127         3.14
array_prop_create       µs      7.55     111        117       22.7       47.5   n/a      8.13        6.23        26.2          8.45     90.6      12.0     13.6       1.92
array_slice             ns    688      36999      40455     2896      12036     n/a   2477        2542        57730         1237     26873     10905      114        84.8
array_length_read       ns     11.5      183        181       18.7      111     n/a     10.0         3.63        81.0         11.9     113        26.4     20.7       2.67
array_length_decr       µs      6.88     114        115       58.2       60.6   n/a      8.04        6.03       119           13.0      84.2      21.0     26.8      17.7
array_hole_length_decr  µs     16.7      137        137       63.3       99.2   n/a      7.16        6.12       149           41.3     136        45.3     25.5      17.2
array_push              µs      9.05      91.4       88.4     13.1       68.8   n/a      6.93        3.15        49.6          7.12     63.9      11.1      7.46      0.938
array_pop               µs      6.53      75.7       75.4     28.4       81.0   n/a      9.59        3.06       133           13.1      68.1      19.8      8.29      1.20
typed_array_read        ns     49.1      422       1003       92.2      296     n/a     43.5        11.4        337           61.4     289        63.0     86.5       4.70
typed_array_write       ns     23.7      406        404       91.0      461     n/a     29.4         9.48       211           54.0     656        56.4     71.5       1.35
arguments_read          ns    142       5295       3934      209       2031     n/a    176          22.6       1572          127          n/a    279      210        27.1
arguments_strict_read   ns    134       3548       3692      215       1877     n/a    168          22.1       1111          133          n/a    233      203        26.0
global_read             ns     11.8      163        164       17.8       79.9   n/a      9.92        2.88        57.4          9.47    142        27.5     16.5       0.688
global_write            ns      7.91     251        249       16.6      137     n/a      6.97        6.09        69.8          6.82    141        14.4     15.2       0.821
global_write_strict     ns      7.51     351        320       15.7      127     n/a      6.92        6.00        70.4          6.67    140        14.4     15.8       0.840
local_destruct          ns     85.7      920        894      144       2493     n/a    129          98.4       1357          130      4018       206      183         7.08
global_destruct         ns    107       1355       1162      107       2010     n/a     99.2        98.3       1085          119      1306       173      198        13.2
global_destruct_strict  ns    107       1373       1370      110       2042     n/a    101          99.1       1134          123      1300       168      194        13.2
global_func_call        ns     29.5      302        300       67.8      328     n/a     20.3         6.11       347           31.0     256        58.9     63.9       0.468
func_call               ns     23.3      249        248       63.1      235     n/a     16.4         2.92       279           26.2     183        58.7     65.2       0.442
func_closure_call       ns     22.7      287        252       71.8      284     n/a     86.5        14.2        295           31.9     194        62.8     62.3       9.97
int_arith               µs      5.49      81.5       81.5      7.89      35.4   n/a      3.87        1.48        31.3          4.00     42.6       9.38     9.80      0.351
float_arith             µs      8.31     136        134        9.52      44.5   n/a      4.15        1.45        34.6          6.05     59.0      12.6     17.5       0.721
map_set_string          µs    102        426        420       98.5      525     n/a    119          97.3        534          137       476       132       56.7      15.4
map_set_int             µs     65.7      277        279       76.1      416     n/a     81.0        61.3        301           68.1    4753        79.9     55.7      14.0
map_set_bigint          µs     95.2      424        433      148           n/a  n/a    104          72.6        488           83.8    8735        84.9    112        75.5
map_delete              µs    128        451        446      122        677     n/a    134         107          514          159          n/a    131       57.6      25.1
weak_map_set            µs     58.2   199192     141152     2339        183     n/a     63.1        79.0        213           53.7        n/a     45.8     39.7      18.7
weak_map_delete         µs    114       4655       4035      138        548     n/a    199         186          542          102          n/a    113       84.8      37.7
array_for               ns    507       8699       7622      915       4259     n/a    446         170         3136          458      4779      1105     1381       115
array_for_in            µs      1.55      26.1       24.2      3.51       9.86  n/a      0.808       0.734       18.0          2.95     12.3       3.74     1.50      1.23
array_for_of            ns    881      14254      12670      844       5469     n/a    391         299        10212          840      5160      1570     2341       295
math_min                µs     15.0      112        110       24.7       89.3   n/a     19.4         1.96        84.8         17.1      89.0      16.5     17.2       0.283
regexp_ascii            µs    100        974        941      183        475     n/a    109         107          371          143      1043       113       47.4      29.7
regexp_utf16            µs    108        973        973      220        416     n/a    130         127          383          165      1315       133       49.0      32.2
regexp_replace          µs    129        966        981      300        493     n/a    160         124          687          252      5388       616       81.8      71.8
string_length           ns     15.0      375        339       18.3      107     n/a      8.94        2.99       132           15.9     116        32.4     28.9       2.99
string_build1           µs      8.82      76.5       82.2     29.1      126     n/a     15.0        15.1         37.8          9.55    109        12.0     10.8       3.00
string_build1x          µs      8.18      83.5       81.9     32.3      133     n/a     29.0        13.7         36.3          9.29    121        12.7     10.4       2.23
string_build2c          µs      8.86      76.1       76.5     29.1      207     n/a     18.6        24.6         37.6          9.63    131        14.5     11.0       2.29
string_build2           µs      8.00      81.0       76.2     29.8      144     n/a     29.7        13.6         93.6         11.4     119        37.6     11.0       2.25
string_build3           µs      7.97      85.6       85.7     23.2      123     n/a     27.2        23.0         95.6         25.1     114        26.1     11.6       2.23
string_build4           µs     26.1       80.3       79.9     30.4      130     n/a     28.6        12.8        102           35.0     123        39.0     10.8       2.24
string_build_large1     µs    170       2162       1807      649     158423     n/a    332         329         2215          196     26463       703      215       145
string_build_large2     µs    210       1836       1839      452     134470     n/a    565         467         2408          717     27362       704      250       147
string_concat           ns    217       1652       1691     1605       1771     n/a   1686        1674         2183          542      3481       598      187       165
string_array_join       ns    322       1613       1552      536        722     n/a    862         874         1970          300      1780       595      241       284
string_template         ns    173        723        773     1325       1556     n/a    394         571         1530          306      2803       353      245       132
int_to_string           ns     35.9      223        228       81.2      212     n/a     79.9        60.0        278           62.4     277        70.8     38.4      10.4
int_toString            ns     49.9      364        361       98.3      277     n/a     80.4        64.9        505           72.0     371        85.3     47.1      16.5
float_to_string         ns    265        979        588      301        301     n/a    215         159          859          141       939       422      129        87.7
float_toString          ns    144        461        463      260        310     n/a    166         135         1065          146      1080       438      134        94.1
float_toFixed           ns    229       1577       1567      436        439     n/a    202         171          842          222       707       194      244       177
float_toPrecision       ns    200        580        765     1879        647     n/a    248         195          870          248       741       274      174       122
float_toExponential     ns    192        550        554     1539        555     n/a    218         178          764          233       744       228      171       122
string_to_int           ns      7.02     112        117       51.0       55.3   n/a     15.4         4.15       150           47.2     157        56.0     14.2       3.48
string_to_float         ns     10.1      122        156       49.9       70.8   n/a     29.2         6.27       183           91.1     184        71.0     30.9      20.7
bigint32_arith          µs      9.33     185        190      116        175     n/a      6.91        2.84        97.6         33.2      98.9      17.7     19.7       2.74
bigint64_arith          µs     23.7      186        184      108        173     n/a      7.11        2.25       115           47.1     184        27.7     23.4      21.2
bigint256_arith         µs     50.7      201        201      121        221     n/a     90.3        59.3        211           98.6     292        59.3     36.4      22.3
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
| date | 2026-11-29T20:23:33+09:00 | 2026-11-29T20:27:24+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.3.0-alpha.0.20261129105739-1b9e8ea0073b | v0.3.0-alpha.0.20261129105739-1b9e8ea0073b |
| github.com/dop251/goja | v0.0.0-20261127213540-516d13cfa287 | v0.0.0-20261127213540-516d13cfa287 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.45.2 | v0.45.2 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.33.6 | v0.33.6 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 4.12 4.29 3.70 | 3.64 4.06 3.73 |
| load-end | 3.64 4.06 3.73 | 3.37 3.79 3.73 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
