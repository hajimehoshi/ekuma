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
Richards      1.00    7.35   7.56  1.32    7.38     47.6   1.15        0.257        6.36         1.19      6.06   1.85    1.37       0.0393
DeltaBlue     1.00    7.44   9.20  1.57    7.19     66.8   1.25        0.309        7.66         1.63      6.97   2.15    1.55       0.0202
Encrypt       1.00   12.8   12.8   1.54    5.82     60.5   0.912       0.258        7.13         1.12       n/a   1.93    1.67       0.0391
Decrypt       1.00   13.3   13.2   1.57    6.04     58.6   0.935       0.257        7.34         1.19       n/a   1.98    1.74       0.0374
RayTrace      1.00   14.7   14.5   1.64   10.8      48.6   1.10        0.369        8.70         1.51     11.1    2.32    1.23       0.0413
Earley        1.00    8.01   8.35  1.19    5.42     48.6   1.27        1.42         6.63         1.43       n/a   1.88    0.756      0.0484
Boyer         1.00    9.40   9.45  1.16    6.49     53.6   0.902       0.455        7.45         0.923      n/a   1.73    0.948      0.0640
RegExp        1.00   16.9   18.3   1.79    9.69       n/a  1.10        0.844       17.6          1.94     44.8   11.0     0.922      0.344
Splay         1.00    6.48   5.98  0.987   3.87     27.9   0.891       0.677        3.77         0.809     4.48   1.26    0.713      0.130
NavierStokes  1.00   16.4   16.0   1.18    6.18     71.8   0.856       0.229        5.48         1.09     10.5    1.93    2.16       0.144
Geomean       1.00   10.6   10.9   1.37    6.63     52.2   1.03        0.418        7.24         1.24      9.97   2.23    1.23       0.0629
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                                      go-quickjs  modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      go-quickjs  JIT         quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.24     9.13     9.38    1.64     9.16      59.1     1.43        0.319        7.90         1.48      7.53     2.30    1.71       0.0488
DeltaBlue     ms      1.94    14.4     17.8     3.03    13.9      129       2.41        0.599       14.8          3.15     13.5      4.17    3.00       0.0392
Encrypt       ms      1.92    24.6     24.5     2.96    11.2      116       1.75        0.495       13.7          2.14       n/a     3.70    3.21       0.0752
Decrypt       ms     35.0    467      461      55.1    212       2055      32.8         9.00       257           41.8        n/a    69.3    60.9        1.31
RayTrace      ms      8.89   131      129      14.5     96.4      432       9.75        3.28        77.3         13.4      98.5     20.6    11.0        0.367
Earley        ms      2.05    16.5     17.2     2.45    11.1       99.8     2.60        2.92        13.6          2.94       n/a     3.85    1.55       0.0995
Boyer         ms     32.8    309      311      38.2    213       1762      29.6        15.0        245           30.3        n/a    56.7    31.2        2.10
RegExp        ms     12.8    217      234      22.9    124           n/a   14.1        10.8        225           24.9     573      141      11.8        4.40
Splay         µs    874     5659     5229     863     3379      24364     778         592         3290          707      3916     1105     623        114
NavierStokes  ms     22.9    375      366      27.1    142       1643      19.6         5.23       125           24.9     239       44.1    49.4        3.31
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                                     go-quickjs  modernc.org/                   QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  go-quickjs  JIT         quickjs       BeastJS  QJS     (C)      --jitless  v8go
empty_loop              1.00     13.6     13.4    1.48     6.87    n/a   0.419       0.470        4.79         0.849      6.94   1.38    1.92       0.184
empty_down_loop         1.00     15.7     17.4    1.84     9.96    n/a   0.421       0.565        5.53         0.963      8.04   1.65    2.08       0.218
empty_down_loop2        1.00     18.6     18.6    1.71     9.57    n/a   1.72        0.544        7.59         1.43      13.2    2.15    2.50       0.211
empty_do_loop           1.00     18.4     18.3    1.87    11.1     n/a   0.439       0.579        6.86         0.951      8.64   2.20    2.13       0.226
date_now                1.00      3.37     3.40   0.976    2.17    n/a   1.06        0.956        2.55         1.10       4.21   0.635   0.822      0.786
date_parse              1.00      2.45     2.41   1.66      n/a    n/a   2.16        2.16         7.57         1.08       6.12   2.09    2.99       2.73
prop_read               1.00     15.3     15.4    1.43    10.1     n/a   0.788       0.230        6.87         0.972      9.86   2.19    1.67       0.0907
prop_write              1.00     16.3     16.0    1.07    11.2     n/a   0.702       0.434        6.61         1.01      10.9    1.87    1.89       0.0617
prop_update             1.00     19.2     19.0    1.98    12.4     n/a   0.509       0.346        6.91         2.15      14.3    1.88    2.76       0.122
prop_create             1.00     10.0     10.0    2.18    12.1     n/a   1.83        1.32         6.49         1.31      10.4    2.10    0.871      0.350
prop_clone              1.00     27.2     27.5    1.46    11.2     n/a   0.800       0.861       20.5          2.77      16.8    5.59    0.190      0.150
prop_delete             1.00     12.2     12.2    2.46    16.6     n/a   1.44        1.38         9.46         1.90       8.01   2.52    1.09       0.890
array_read              1.00     14.7     14.1    1.98     8.50    n/a   0.808       0.262        6.69         0.979     12.1    2.46    2.57       0.164
array_write             1.00     11.4     11.6    1.26    15.3     n/a   0.796       0.390        6.91         1.09      30.8    1.73    3.09       0.0715
array_update            1.00     15.7     26.1    2.65    10.7     n/a   0.514       0.403        6.94         1.80      19.2    1.97    4.12       0.151
array_prop_create       1.00     15.9     16.2    3.11     6.88    n/a   1.06        0.822        3.57         1.11      12.4    1.57    1.77       0.247
array_slice             1.00     50.5     48.9    3.74    17.6     n/a   3.49        3.41        95.1          2.01      42.2   18.4     0.195      0.134
array_length_read       1.00     15.7     15.4    1.55     8.77    n/a   0.795       0.314        7.17         1.02       9.90   2.26    1.85       0.248
array_length_decr       1.00     16.6     16.3    8.44     8.83    n/a   1.06        0.860       16.7          1.92      11.9    3.03    3.68       2.47
array_hole_length_decr  1.00      8.05     8.50   3.94     6.86    n/a   0.461       0.385        9.67         2.61       8.85   2.87    1.64       1.16
array_push              1.00     10.1     11.0    1.70     7.84    n/a   0.768       0.354        5.20         0.776      7.06   1.28    0.826      0.104
array_pop               1.00     12.3     12.1    4.65    13.2     n/a   1.62        0.492       21.2          2.11      11.6    3.19    1.43       0.198
typed_array_read        1.00      6.97     6.62   1.25     4.41    n/a   0.624       0.160        5.37         0.984      4.59   1.03    1.43       0.0822
typed_array_write       1.00     16.6     17.0    3.92    19.5     n/a   1.21        0.397        8.84         2.11      26.2    2.36    2.80       0.0583
arguments_read          1.00     23.2     24.3    1.36    12.7     n/a   1.17        0.143        9.25         0.830       n/a   1.74    1.22       0.161
arguments_strict_read   1.00     23.5     26.2    1.40    14.2     n/a   1.13        0.147        7.43         0.865       n/a   1.64    1.45       0.171
global_read             1.00     13.2     12.7    1.41     6.77    n/a   0.787       0.224        4.43         0.732      8.13   2.05    1.30       0.0546
global_write            1.00     32.0     32.0    2.14    18.0     n/a   0.919       0.845        9.51         0.889     18.7    1.94    2.08       0.109
global_write_strict     1.00     37.7     38.4    2.00    16.1     n/a   0.870       0.786        8.89         0.917     17.9    1.85    1.97       0.105
local_destruct          1.00     10.0      9.99   1.48    24.4     n/a   1.28        0.977       14.1          1.54      50.6    2.30    2.26       0.0849
global_destruct         1.00     13.0     12.0    1.09    21.3     n/a   1.01        0.960       11.4          1.19      13.2    1.79    1.94       0.132
global_destruct_strict  1.00     13.1     13.6    1.08    20.3     n/a   0.976       0.966       10.7          1.16      12.6    1.67    1.91       0.130
global_func_call        1.00      9.54     9.63   2.18     7.87    n/a   0.553       0.168       11.9          1.04       7.59   1.86    2.18       0.0142
func_call               1.00      9.71     9.48   2.34     8.62    n/a   0.558       0.111       10.8          1.00       7.04   2.17    2.43       0.0169
func_closure_call       1.00     10.6     10.6    3.12    12.2     n/a   3.90        0.624       12.9          1.42       8.21   2.71    2.67       0.431
int_arith               1.00     17.2     18.4    1.69     7.55    n/a   0.824       0.308        6.40         0.843      9.37   2.04    2.06       0.0731
float_arith             1.00     18.1     17.9    1.37     6.06    n/a   0.554       0.195        5.06         0.869      8.37   1.65    2.28       0.0993
map_set_string          1.00      4.28     4.26   1.01     5.50    n/a   1.23        0.964        5.92         1.42       4.83   1.38    0.585      0.219
map_set_int             1.00      4.23     4.40   1.13     6.39    n/a   1.27        0.976        4.71         1.06      71.5    1.20    0.862      0.246
map_set_bigint          1.00      4.75     4.20   1.43      n/a    n/a   1.01        0.678        4.66         0.826     85.9    0.829   1.07       0.965
map_delete              1.00      3.52     3.56   0.808    5.18    n/a   1.03        0.816        3.99         1.20        n/a   1.05    0.481      0.194
weak_map_set            1.00   3491     3396     38.3      3.18    n/a   1.02        1.40         3.77         0.900       n/a   0.770   0.693      0.311
weak_map_delete         1.00     39.3     34.4    1.17     4.58    n/a   1.68        1.61         3.97         0.761       n/a   0.925   0.725      0.301
array_for               1.00     13.5     13.5    1.57     7.70    n/a   0.802       0.310        5.90         0.886      8.93   2.22    2.44       0.190
array_for_in            1.00     15.4     15.5    2.18     6.22    n/a   0.551       0.479       11.0          1.73       7.71   2.15    0.946      0.746
array_for_of            1.00      7.70     7.88   1.08     6.76    n/a   0.505       0.368       12.7          1.09       6.00   1.77    2.96       0.366
math_min                1.00      7.74     7.71   1.74     5.51    n/a   0.975       0.136        5.87         1.18       6.41   1.18    1.22       0.0198
regexp_ascii            1.00      8.57    14.3    2.29     4.10    n/a   1.02        0.997        3.48         1.30       9.58   1.04    0.429      0.281
regexp_utf16            1.00      8.50     8.85   1.97     3.70    n/a   1.17        1.38         3.42         1.49       9.63   1.17    0.456      0.299
regexp_replace          1.00      7.45     7.56   2.34     3.87    n/a   1.27        1.00         5.58         2.08      42.9    5.11    0.658      0.508
string_length           1.00     24.1     24.4    1.29     8.81    n/a   0.917       0.241        9.32         0.706      7.96   1.93    1.94       0.210
string_build1           1.00     10.9     10.7    4.15    18.2     n/a   2.07        1.98         5.16         1.39      15.9    1.78    1.58       0.345
string_build1x          1.00     10.9     10.8    4.08    18.4     n/a   4.04        1.91         5.07         1.42      15.3    1.68    1.54       0.319
string_build2c          1.00     10.1     10.0    3.87    26.7     n/a   1.86        1.87         4.89         1.27      16.9    1.91    1.45       0.295
string_build2           1.00     10.9     10.6    4.01    18.1     n/a   3.97        4.44        12.7          1.62      16.6    5.27    1.56       0.324
string_build3           1.00     11.9     11.9    3.27    17.6     n/a   3.86        3.27        13.2          3.57      15.9    3.63    1.60       0.305
string_build4           1.00      3.09     3.16   1.25     5.29    n/a   1.13        0.517        4.00         1.48       4.76   1.47    0.427      0.0875
string_build_large1     1.00      9.56     9.47   3.26   815       n/a   1.72        1.90        12.9          1.13     151      4.09    1.24       0.844
string_build_large2     1.00      8.86     8.92   2.15   631       n/a   2.63        2.18        11.1          3.38     127      3.31    1.19       0.693
string_concat           1.00      7.77     7.58   7.50     8.20    n/a   7.91        7.66         9.82         2.47      16.1    2.78    0.871      0.757
string_array_join       1.00      6.58     6.44   2.34     3.08    n/a   3.61        3.63         8.56         1.31       7.62   2.58    1.03       0.969
string_template         1.00      4.31     4.26   7.94     9.18    n/a   2.33        3.32         8.99         1.81      16.7    2.15    1.56       1.18
int_to_string           1.00      6.23     6.33   2.22     5.83    n/a   2.32        1.71         7.51         1.71       7.75   1.79    1.03       0.289
int_toString            1.00      7.28     7.40   2.05     5.78    n/a   1.68        1.26         9.90         1.46       7.72   1.71    0.954      0.331
float_to_string         1.00      3.54     3.48   1.88     1.87    n/a   1.45        1.20         6.66         1.75       6.79   3.09    0.961      0.666
float_toString          1.00      3.18     3.48   1.82     2.15    n/a   1.11        0.922        7.27         0.997      6.91   2.94    0.937      0.631
float_toFixed           1.00      7.74     7.67   2.10     2.16    n/a   0.998       0.820        3.52         0.963      3.46   0.936   1.20       0.852
float_toPrecision       1.00      2.91     2.89   7.60     2.64    n/a   1.01        0.802        3.70         1.11       3.60   1.07    0.844      0.611
float_toExponential     1.00      2.88     2.89   7.96     2.86    n/a   1.14        0.922        3.94         1.19       3.81   1.17    0.899      0.631
string_to_int           1.00     16.4     17.1    7.19     8.84    n/a   2.23        0.594       21.7          6.75      22.7    8.22    2.03       0.516
string_to_float         1.00     12.1     15.5    4.98     6.94    n/a   3.01        0.640       18.7          9.21      18.1    7.15    3.08       2.05
bigint32_arith          1.00     22.5     22.4   13.7     21.2     n/a   0.837       0.271       10.4          3.89      12.1    2.18    2.43       0.429
bigint64_arith          1.00      7.44     7.41   4.36     7.06    n/a   0.285       0.0910       4.49         1.79       6.85   1.07    0.899      0.369
bigint256_arith         1.00      3.72     3.74   2.27     3.65    n/a   1.58        1.13         3.89         1.82       5.39   1.09    0.670      0.414
Geomean                 1.00     11.3     11.5    2.34     9.16    n/a   1.16        0.696        7.48         1.37      11.9    2.00    1.35       0.255
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                                  go-quickjs  modernc.org/                     QuickJS   v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  go-quickjs  JIT         quickjs       BeastJS  QJS       (C)       --jitless  v8go
empty_loop              ns      2.99      40.7       40.1      4.43      20.5   n/a      1.25        1.40        14.3          2.54     20.7       4.12     5.75      0.551
empty_down_loop         ns      2.52      39.5       43.8      4.63      25.1   n/a      1.06        1.42        13.9          2.42     20.2       4.14     5.24      0.549
empty_down_loop2        ns      2.58      48.1       48.0      4.40      24.7   n/a      4.44        1.40        19.6          3.68     34.0       5.55     6.45      0.545
empty_do_loop           ns      2.42      44.4       44.3      4.51      26.9   n/a      1.06        1.40        16.6          2.30     20.9       5.33     5.14      0.547
date_now                ns     36.7      124        125       35.8       79.6   n/a     38.7        35.0         93.7         40.2     154        23.3     30.1      28.8
date_parse              µs      1.40       3.44       3.38     2.33        n/a  n/a      3.03        3.03        10.6          1.51      8.58      2.93     4.20      3.83
prop_read               ns     12.5      191        193       17.9      126     n/a      9.88        2.88        86.2         12.2     124        27.4     21.0       1.14
prop_write              ns      8.89     145        142        9.47     100     n/a      6.24        3.86        58.8          8.96     96.5      16.6     16.8       0.549
prop_update             ns     14.8      283        280       29.2      184     n/a      7.50        5.11       102           31.6     211        27.7     40.7       1.79
prop_create             ns    270       2703       2709      588       3264     n/a    495         355         1750          352      2797       567      235        94.5
prop_clone              ns    140       3793       3836      203       1561     n/a    112         120         2857          386      2339       780       26.6      20.9
prop_delete             ns    461       5624       5632     1133       7639     n/a    663         637         4365          876      3694      1164      504       411
array_read              ns     28.5      420        403       56.6      242     n/a     23.1         7.49       191           27.9     344        70.1     73.2       4.67
array_write             ns     20.4      233        236       25.6      311     n/a     16.2         7.94       141           22.2     628        35.2     63.0       1.46
array_update            ns     31.6      498        826       84.0      337     n/a     16.3        12.7        220           57.0     606        62.4    130         4.79
array_prop_create       µs      7.59     121        123       23.6       52.2   n/a      8.01        6.23        27.1          8.41     94.2      11.9     13.4       1.87
array_slice             ns    737      37204      36046     2752      12978     n/a   2574        2511        70103         1478     31120     13586      144        98.9
array_length_read       ns     11.7      184        180       18.1      102     n/a      9.27        3.67        83.7         11.9     116        26.4     21.6       2.90
array_length_decr       µs      6.96     115        113       58.8       61.5   n/a      7.36        5.99       116           13.4      82.8      21.1     25.7      17.2
array_hole_length_decr  µs     15.5      125        132       61.1      106     n/a      7.14        5.97       150           40.4     137        44.4     25.5      17.9
array_push              µs      9.02      91.0       99.2     15.3       70.7   n/a      6.93        3.19        46.9          7.00     63.7      11.5      7.45      0.941
array_pop               µs      6.16      75.6       74.7     28.6       81.3   n/a      9.98        3.03       131           13.0      71.3      19.7      8.83      1.22
typed_array_read        ns     62.1      433        411       77.3      274     n/a     38.7         9.93       334           61.1     285        63.8     88.9       5.11
typed_array_write       ns     23.4      389        399       91.8      458     n/a     28.4         9.31       207           49.4     615        55.2     65.7       1.37
arguments_read          ns    159       3685       3861      215       2011     n/a    186          22.6       1467          132          n/a    276      193        25.5
arguments_strict_read   ns    150       3521       3922      210       2136     n/a    170          22.0       1114          130          n/a    246      217        25.6
global_read             ns     12.7      168        162       17.9       86.0   n/a      9.99        2.84        56.2          9.29    103        26.0     16.5       0.694
global_write            ns      7.30     233        233       15.6      131     n/a      6.71        6.17        69.4          6.48    136        14.2     15.2       0.797
global_write_strict     ns      7.76     292        298       15.5      125     n/a      6.75        6.09        69.0          7.11    138        14.3     15.3       0.813
local_destruct          ns     84.3      846        842      125       2054     n/a    108          82.3       1187          130      4264       194      190         7.16
global_destruct         ns     98.4     1276       1185      107       2098     n/a     99.0        94.5       1125          117      1302       176      190        13.0
global_destruct_strict  ns    102       1336       1378      110       2059     n/a     99.1        98.1       1083          118      1285       170      194        13.2
global_func_call        ns     31.3      299        302       68.4      247     n/a     17.3         5.27       374           32.5     238        58.3     68.3       0.443
func_call               ns     26.4      256        250       61.9      228     n/a     14.8         2.94       286           26.5     186        57.5     64.1       0.445
func_closure_call       ns     23.0      243        244       71.7      282     n/a     89.7        14.4        296           32.7     189        62.4     61.4       9.92
int_arith               µs      4.60      79.3       84.4      7.76      34.7   n/a      3.79        1.42        29.4          3.88     43.1       9.40     9.46      0.336
float_arith             µs      7.46     135        133       10.2       45.2   n/a      4.13        1.45        37.7          6.48     62.4      12.3     17.0       0.741
map_set_string          µs     96.5      413        411       97.0      530     n/a    119          93.0        571          137       466       133       56.4      21.1
map_set_int             µs     63.2      267        278       71.8      404     n/a     80.4        61.7        298           66.9    4525        75.9     54.5      15.6
map_set_bigint          µs    101        479        424      144           n/a  n/a    101          68.4        471           83.3    8675        83.7    108        97.4
map_delete              µs    129        455        460      104        669     n/a    133         105          515          154          n/a    136       62.1      25.1
weak_map_set            µs     58.0   202477     196976     2219        184     n/a     59.0        81.0        219           52.2        n/a     44.6     40.2      18.0
weak_map_delete         µs    115       4528       3965      134        529     n/a    193         185          458           87.7        n/a    107       83.7      34.7
array_for               ns    527       7117       7134      829       4061     n/a    423         164         3112          467      4709      1173     1288       100
array_for_in            µs      1.56      24.1       24.3      3.41       9.73  n/a      0.863       0.750       17.2          2.71     12.1       3.36     1.48      1.17
array_for_of            ns    768       5914       6059      828       5196     n/a    388         283         9772          835      4610      1363     2272       281
math_min                µs     13.8      107        106       23.9       76.0   n/a     13.4         1.88        81.0         16.2      88.4      16.2     16.8       0.273
regexp_ascii            µs    104        892       1489      239        426     n/a    106         104          363          136       997       109       44.6      29.2
regexp_utf16            µs    109        924        963      214        403     n/a    127         150          372          161      1046       127       49.6      32.5
regexp_replace          µs    120        895        908      281        465     n/a    153         121          670          250      5153       613       79.0      61.0
string_length           ns     13.7      332        335       17.7      121     n/a     12.6         3.31       128            9.70    109        26.5     26.7       2.88
string_build1           µs      7.00      76.6       75.3     29.1      127     n/a     14.5        13.9         36.1          9.77    112        12.5     11.1       2.42
string_build1x          µs      7.08      77.0       76.7     28.9      130     n/a     28.6        13.5         35.9         10.0     108        11.9     10.9       2.26
string_build2c          µs      7.51      75.5       75.3     29.1      201     n/a     14.0        14.0         36.7          9.56    127        14.3     10.9       2.22
string_build2           µs      7.11      77.6       75.5     28.5      129     n/a     28.2        31.6         90.5         11.5     118        37.5     11.1       2.31
string_build3           µs      7.35      87.2       87.6     24.1      129     n/a     28.4        24.0         97.0         26.2     117        26.7     11.7       2.25
string_build4           µs     26.8       83.1       84.8     33.4      142     n/a     30.3        13.9        107           39.7     128        39.5     11.5       2.35
string_build_large1     µs    174       1667       1652      569     142161     n/a    300         331         2247          198     26300       714      216       147
string_build_large2     µs    214       1897       1910      460     135174     n/a    564         467         2375          724     27274       708      255       148
string_concat           ns    221       1715       1672     1654       1809     n/a   1746        1690         2166          545      3549       614      192       167
string_array_join       ns    235       1548       1515      550        726     n/a    850         855         2014          309      1794       607      243       228
string_template         ns    167        718        709     1323       1530     n/a    389         553         1497          302      2790       359      260       196
int_to_string           ns     35.9      224        227       79.6      209     n/a     83.3        61.4        270           61.4     278        64.1     36.9      10.4
int_toString            ns     49.3      359        364      101        285     n/a     82.6        61.9        488           71.7     380        84.4     47.0      16.3
float_to_string         ns    133        471        463      250        249     n/a    193         160          886          233       903       411      128        88.6
float_toString          ns    147        468        512      268        316     n/a    163         136         1068          146      1016       432      138        92.7
float_toFixed           ns    204       1582       1566      429        441     n/a    204         168          718          197       707       191      246       174
float_toPrecision       ns    208        605        601     1579        549     n/a    210         167          768          230       747       222      175       127
float_toExponential     ns    198        569        571     1573        565     n/a    225         182          778          234       753       231      178       125
string_to_int           ns      7.00     114        120       50.3       61.8   n/a     15.6         4.15       152           47.2     159        57.5     14.2       3.61
string_to_float         ns     10.1      123        157       50.3       70.1   n/a     30.4         6.47       189           93.1     183        72.2     31.1      20.7
bigint32_arith          µs      8.38     188        188      114        178     n/a      7.01        2.27        87.4         32.6     101        18.3     20.4       3.60
bigint64_arith          µs     25.2      187        187      110        178     n/a      7.18        2.29       113           45.2     173        27.0     22.7       9.30
bigint256_arith         µs     54.2      202        202      123        198     n/a     85.8        61.5        211           98.8     292        58.9     36.3      22.4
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
| date | 2026-11-30T00:39:55+09:00 | 2026-11-30T00:43:40+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.3.0-alpha.0.20261129153650-cf7ec8e8b3f9 | v0.3.0-alpha.0.20261129153650-cf7ec8e8b3f9 |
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
| load-start | 4.47 5.60 5.13 | 4.41 4.90 4.93 |
| load-end | 4.41 4.90 4.93 | 4.14 5.08 5.14 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
