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
Richards      1.00    7.68   7.15  1.27    7.04     45.4   1.10        0.216        6.15         1.14      5.91   1.77    1.32       0.0382
DeltaBlue     1.00    7.57   7.57  1.58    7.25     63.1   1.24        0.195        7.57         1.63      6.88   2.15    1.57       0.0196
Encrypt       1.00   11.8   11.8   1.37    5.21     49.7   0.819       0.184        6.40         1.03       n/a   1.73    1.56       0.0350
Decrypt       1.00   12.4   12.3   1.44    5.53     53.0   0.854       0.191        6.84         1.10       n/a   1.82    1.59       0.0341
RayTrace      1.00   14.6   14.7   1.63   11.0      48.0   1.15        0.381        8.72         1.52     11.1    2.32    1.25       0.0412
Earley        1.00    7.88   8.02  1.15    5.32     46.9   1.19        0.681        6.46         1.38       n/a   1.81    0.719      0.0451
Boyer         1.00    9.54   9.44  1.16    6.58     53.3   0.904       0.438        7.56         0.913      n/a   1.70    0.931      0.0608
RegExp        1.00   16.9   16.9   1.69    9.40       n/a  1.08        0.824       17.4          1.91     43.8   11.0     0.920      0.335
Splay         1.00    6.57   6.59  1.07    4.19     32.5   0.977       0.731        4.09         0.839     4.88   1.35    0.864      0.142
NavierStokes  1.00   17.3   17.2   1.23    6.34     75.3   0.901       0.219        5.64         1.14     11.0    2.01    2.22       0.136
Geomean       1.00   10.6   10.5   1.34    6.53     50.7   1.01        0.342        7.15         1.22     10.1    2.19    1.23       0.0604
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                                      go-quickjs  modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      go-quickjs  JIT         quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.29     9.94     9.25    1.65     9.11      58.7     1.43        0.280        7.97         1.47      7.65     2.29    1.71       0.0494
DeltaBlue     ms      1.94    14.7     14.7     3.06    14.1      123       2.41        0.378       14.7          3.17     13.4      4.19    3.04       0.0381
Encrypt       ms      2.15    25.2     25.3     2.94    11.2      107       1.76        0.394       13.7          2.20       n/a     3.72    3.35       0.0750
Decrypt       ms     38.0    470      469      54.8    210       2015      32.5         7.26       260           41.8        n/a    69.2    60.6        1.30
RayTrace      ms      8.92   130      131      14.6     98.0      428      10.2         3.40        77.8         13.5      98.7     20.7    11.1        0.367
Earley        ms      2.15    17.0     17.2     2.47    11.4      101       2.57        1.47        13.9          2.96       n/a     3.90    1.55       0.0970
Boyer         ms     33.0    315      312      38.1    217       1758      29.8        14.4        250           30.1        n/a    56.1    30.7        2.01
RegExp        ms     13.1    221      221      22.2    123           n/a   14.2        10.8        228           25.1     574      144      12.1        4.39
Splay         µs    810     5321     5336     868     3397      26306     791         592         3314          680      3952     1094     700        115
NavierStokes  ms     21.9    380      376      26.9    139       1648      19.7         4.79       123           25.0     240       44.1    48.7        2.98
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                                     go-quickjs  modernc.org/                   QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  go-quickjs  JIT         quickjs       BeastJS  QJS     (C)      --jitless  v8go
empty_loop              1.00     17.4     17.8    1.94     8.97    n/a   0.542       0.604        6.12         1.01       8.91   1.79    2.47       0.235
empty_down_loop         1.00     16.4     16.2    1.80     9.83    n/a   0.427       0.573        5.71         0.922      8.19   1.66    2.08       0.218
empty_down_loop2        1.00     19.6     20.1    1.80    10.0     n/a   1.79        0.571        7.81         1.50      13.7    2.23    2.59       0.224
empty_do_loop           1.00     18.5     19.0    1.86    10.9     n/a   0.443       0.573        7.56         0.987      8.65   2.25    2.15       0.225
date_now                1.00      3.34     3.38   1.11     2.25    n/a   1.08        0.987        2.59         1.11       4.07   0.628   0.844      0.671
date_parse              1.00      2.44     2.47   1.56      n/a    n/a   2.03        2.06         7.65         1.10       6.07   2.18    2.89       2.77
prop_read               1.00     16.2     16.6    1.53    10.9     n/a   0.835       0.260        7.36         1.02      10.4    2.31    1.80       0.0962
prop_write              1.00     18.6     19.5    1.25    12.8     n/a   0.801       0.252        7.68         1.15      12.6    2.15    2.21       0.0705
prop_update             1.00     20.3     20.1    2.11    13.0     n/a   0.510       0.117        7.39         1.38      15.2    1.98    2.93       0.116
prop_create             1.00     10.2     10.7    2.24    12.5     n/a   1.90        1.37         6.73         1.45      10.8    2.21    0.907      0.365
prop_clone              1.00     26.8     27.0    1.40    11.1     n/a   0.777       0.826       19.8          2.73      16.6    5.49    0.192      0.148
prop_delete             1.00     11.9     11.9    2.42    16.5     n/a   1.41        1.33         9.60         1.84       7.80   2.41    1.09       0.905
array_read              1.00     14.1     14.5    1.85     8.31    n/a   0.793       0.262        5.96         0.880     10.3    2.18    2.62       0.164
array_write             1.00     12.0     11.6    1.25    11.0     n/a   0.712       0.369        6.96         1.12      31.8    1.65    3.19       0.0696
array_update            1.00     16.3     18.6    2.62    10.4     n/a   0.513       0.395        6.79         1.76      19.5    2.12    4.18       0.134
array_prop_create       1.00     18.6     17.5    3.35     6.94    n/a   1.19        0.892        3.90         1.24      13.5    1.73    2.02       0.278
array_slice             1.00     53.5     53.7    3.96    23.2     n/a   3.65        3.63        86.5          1.77      38.9   14.7     0.166      0.133
array_length_read       1.00     16.4     16.9    1.63     9.29    n/a   0.945       0.263        7.24         1.06      10.4    2.39    1.96       0.262
array_length_decr       1.00     16.7     16.5    8.34     9.00    n/a   1.04        0.843       16.3          2.16      12.0    2.99    3.70       2.49
array_hole_length_decr  1.00      8.25     8.02   3.71     6.08    n/a   0.457       0.373        9.55         2.83       8.75   2.86    1.63       1.11
array_push              1.00     10.3     10.7    1.45     7.86    n/a   0.747       0.326        5.74         0.773      7.20   1.32    0.885      0.105
array_pop               1.00     12.2     12.5    4.77    13.4     n/a   1.52        0.467       20.8          2.36      12.7    3.23    1.40       0.198
typed_array_read        1.00      7.85     7.73   1.43     5.09    n/a   0.776       0.138        6.12         1.16       5.25   1.21    1.62       0.0888
typed_array_write       1.00     17.6     18.0    3.92    19.8     n/a   1.14        0.398        9.25         2.18      27.7    2.47    2.91       0.0589
arguments_read          1.00     23.0     23.3    1.37    11.8     n/a   1.07        0.109        9.29         0.823       n/a   1.72    1.46       0.150
arguments_strict_read   1.00     23.3     23.5    1.41    12.7     n/a   1.11        0.114        7.30         0.826       n/a   1.56    1.30       0.166
global_read             1.00     15.8     15.3    1.65     7.69    n/a   0.897       0.277        5.21         0.818      9.61   2.43    1.53       0.0638
global_write            1.00     35.0     37.8    2.31    18.7     n/a   1.00        0.885       10.2          0.967     20.4    2.11    2.26       0.119
global_write_strict     1.00     46.6     43.4    2.31    18.2     n/a   0.996       0.883       10.4          0.987     23.7    2.15    3.05       0.124
local_destruct          1.00     10.8     11.0    1.53    26.1     n/a   1.40        1.07        15.2          1.66      49.8    2.40    2.34       0.0895
global_destruct         1.00     11.6     11.8    1.10    21.0     n/a   1.03        0.985       10.9          1.18      13.3    1.72    1.96       0.129
global_destruct_strict  1.00     13.3     13.1    1.10    20.9     n/a   1.04        0.983       10.9          1.20      13.2    1.71    1.97       0.130
global_func_call        1.00      9.59     9.49   2.13     7.54    n/a   0.563       0.0967       9.27         0.884      7.13   1.87    2.18       0.0147
func_call               1.00     10.6     10.7    2.71    10.1     n/a   0.677       0.987       12.6          1.17       7.82   2.49    2.84       0.0198
func_closure_call       1.00     11.3     11.6    3.33    13.0     n/a   3.93        1.17        13.1          1.40       8.73   2.92    2.84       0.440
int_arith               1.00     16.4     16.7    1.85     7.06    n/a   0.728       0.288        6.00         0.817      8.43   1.95    1.96       0.0694
float_arith             1.00     17.7     17.9    1.23     5.80    n/a   0.646       0.189        4.61         0.807      7.64   1.60    2.24       0.0960
map_set_string          1.00      3.89     3.87   0.904    4.86    n/a   1.12        0.887        4.75         1.33       4.36   1.23    0.523      0.207
map_set_int             1.00      4.41     4.34   1.16     6.40    n/a   1.26        0.962        4.63         1.05      72.0    1.23    0.867      0.216
map_set_bigint          1.00      4.03     3.96   1.38      n/a    n/a   0.988       0.689        4.44         0.779     82.3    0.796   1.03       0.687
map_delete              1.00      3.32     3.32   0.775    4.97    n/a   0.986       0.789        3.73         1.16        n/a   0.946   0.436      0.184
weak_map_set            1.00   2125     3224     37.0      3.03    n/a   1.01        1.42         3.55         0.926       n/a   0.730   0.647      0.305
weak_map_delete         1.00     31.9     31.8    1.16     4.59    n/a   1.69        1.61         4.04         0.756       n/a   0.928   0.707      0.300
array_for               1.00     13.5     13.4    1.57     7.65    n/a   0.802       0.286        5.87         0.863      9.30   2.07    2.33       0.180
array_for_in            1.00     17.0     16.9    2.41     7.13    n/a   0.556       0.520       12.4          1.89       8.41   2.41    1.03       0.829
array_for_of            1.00      7.84     7.87   1.06     6.72    n/a   0.526       0.418       12.7          1.08       6.21   1.74    3.01       0.365
math_min                1.00      7.94    10.1    1.72     5.47    n/a   0.972       0.106        5.91         1.14       6.08   1.17    1.22       0.0199
regexp_ascii            1.00      9.03     8.91   1.71     4.15    n/a   1.05        1.03         3.67         1.37      11.3    1.12    0.448      0.292
regexp_utf16            1.00      8.72     8.79   2.07     3.91    n/a   1.21        1.19         3.54         1.53      10.2    1.21    0.450      0.287
regexp_replace          1.00      7.47     7.82   2.32     3.90    n/a   1.27        0.988        5.45         1.99      41.4    5.08    0.654      0.512
string_length           1.00     25.7     26.1    1.39     8.12    n/a   0.714       0.224        9.98         0.759      8.40   2.08    2.08       0.157
string_build1           1.00     11.2     11.1    4.18    18.3     n/a   2.01        2.08         5.19         1.43      15.8    1.75    1.58       0.322
string_build1x          1.00     11.0     11.0    4.15    18.5     n/a   4.10        1.97         5.23         1.39      15.9    1.78    1.55       0.326
string_build2c          1.00     10.2     10.4    3.94    26.8     n/a   1.86        1.96         4.97         1.29      16.9    1.91    1.41       0.303
string_build2           1.00     10.9     10.9    4.09    18.5     n/a   4.00        1.96        13.2          1.62      17.3    5.40    1.57       0.323
string_build3           1.00     11.8     11.9    3.16    17.7     n/a   3.77        3.26        13.1          3.56      15.7    3.69    1.57       0.305
string_build4           1.00      2.93     2.97   1.20     4.89    n/a   1.04        0.486        3.75         1.25       4.38   1.41    0.395      0.0806
string_build_large1     1.00      8.70     8.75   3.08   752       n/a   1.55        1.95        12.3          1.09     146      3.89    1.19       0.786
string_build_large2     1.00      9.29     8.83   2.12   624       n/a   2.54        2.22        11.1          3.27     129      3.23    1.14       0.671
string_concat           1.00      6.31     6.38   6.62     7.23    n/a   6.49        6.56         8.29         2.06      13.5    2.35    0.733      0.634
string_array_join       1.00      6.59     6.52   2.31     3.04    n/a   3.63        3.67         8.52         1.35       7.56   2.56    1.01       0.937
string_template         1.00      6.00     6.07  11.1     13.1     n/a   3.39        4.83        12.8          2.65      24.7    3.10    2.14       1.13
int_to_string           1.00      5.75     5.88   2.09     5.48    n/a   2.03        1.57         7.10         1.80       7.25   1.67    0.986      0.276
int_toString            1.00      7.66     7.50   2.07     5.62    n/a   1.64        1.28        10.1          1.54       7.81   1.76    0.992      0.343
float_to_string         1.00      3.58     3.70   1.82     1.91    n/a   1.39        1.20         6.39         1.11       6.58   3.04    0.946      0.00250
float_toString          1.00      3.30     3.27   1.81     2.21    n/a   1.14        0.963        7.54         1.01       7.08   2.92    0.938      0.630
float_toFixed           1.00      8.12     7.96   2.17     2.26    n/a   1.05        0.860        3.59         0.989      3.56   0.977   1.20       0.914
float_toPrecision       1.00      3.05     3.02   7.81     2.77    n/a   1.09        0.880        4.09         1.18       3.82   1.14    0.895      0.629
float_toExponential     1.00      2.98     2.95   8.07     2.97    n/a   1.16        0.943        4.05         1.22       3.91   1.20    0.930      0.649
string_to_int           1.00     12.0     12.6    5.37     5.90    n/a   1.61        0.148       16.2          5.04      17.0    6.10    1.51       0.375
string_to_float         1.00     10.8     13.5    4.41     6.07    n/a   2.56        0.312       15.9          8.04      15.7    6.14    2.65       1.77
bigint32_arith          1.00     24.3     22.7   14.3     21.5     n/a   0.897       0.170       10.4          3.93      12.1    2.17    2.45       0.439
bigint64_arith          1.00      7.29     7.46   4.32     6.82    n/a   0.312       0.0623       4.50         1.72       6.65   1.09    0.887      0.393
bigint256_arith         1.00      3.75     3.71   2.75     3.53    n/a   1.45        1.11         3.98         1.86       5.44   1.11    0.666      0.578
Geomean                 1.00     11.4     11.6    2.37     9.21    n/a   1.17        0.666        7.56         1.37      12.1    2.02    1.37       0.235
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                                  go-quickjs  modernc.org/                     QuickJS   v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  go-quickjs  JIT         quickjs       BeastJS  QJS       (C)       --jitless  v8go
empty_loop              ns      2.31      40.3       41.1      4.48      20.7   n/a      1.25        1.40        14.2          2.34     20.6       4.14     5.70      0.543
empty_down_loop         ns      2.50      40.9       40.4      4.48      24.5   n/a      1.07        1.43        14.2          2.30     20.4       4.15     5.20      0.544
empty_down_loop2        ns      2.43      47.6       48.8      4.37      24.3   n/a      4.36        1.39        19.0          3.65     33.2       5.43     6.28      0.544
empty_do_loop           ns      2.42      44.9       46.1      4.49      26.4   n/a      1.07        1.39        18.3          2.39     20.9       5.46     5.20      0.545
date_now                ns     35.9      120        121       39.8       81.0   n/a     38.8        35.5         93.1         39.9     146        22.6     30.3      24.1
date_parse              µs      1.40       3.43       3.46     2.19        n/a  n/a      2.85        2.88        10.7          1.55      8.51      3.06     4.05      3.89
prop_read               ns     11.7      189        194       17.9      128     n/a      9.77        3.04        86.1         11.9     122        27.0     21.0       1.13
prop_write              ns      7.71     143        150        9.66      98.3   n/a      6.18        1.94        59.2          8.87     97.3      16.5     17.0       0.544
prop_update             ns     13.7      279        276       29.0      178     n/a      7.00        1.60       101           18.9     209        27.2     40.2       1.59
prop_create             ns    257       2623       2735      575       3215     n/a    488         351         1727          373      2764       566      233        93.6
prop_clone              ns    140       3745       3774      196       1546     n/a    109         116         2766          382      2326       769       26.8      20.6
prop_delete             ns    468       5584       5562     1133       7724     n/a    660         625         4498          863      3653      1128      510       424
array_read              ns     28.6      405        415       53.1      238     n/a     22.7         7.52       171           25.2     295        62.5     75.2       4.71
array_write             ns     19.6      235        229       24.5      216     n/a     14.0         7.25       137           22.0     624        32.4     62.7       1.37
array_update            ns     30.7      500        572       80.7      321     n/a     15.8        12.2        209           54.2     599        65.2    129         4.10
array_prop_create       µs      6.84     127        120       22.9       47.5   n/a      8.13        6.11        26.7          8.49     92.1      11.8     13.8       1.90
array_slice             ns    698      37344      37478     2763      16231     n/a   2549        2534        60410         1234     27172     10295      116        92.8
array_length_read       ns     11.2      184        188       18.2      104     n/a     10.6         2.93        80.8         11.8     116        26.7     21.9       2.92
array_length_decr       µs      7.07     118        117       59.0       63.6   n/a      7.33        5.96       115           15.2      85.0      21.2     26.1      17.6
array_hole_length_decr  µs     15.9      131        128       59.0       96.8   n/a      7.28        5.95       152           45.1     139        45.6     26.0      17.6
array_push              µs      8.90      91.9       95.0     12.9       69.9   n/a      6.64        2.90        51.1          6.88     64.1      11.7      7.88      0.934
array_pop               µs      6.24      76.0       78.3     29.8       83.6   n/a      9.47        2.91       130           14.8      79.0      20.2      8.77      1.24
typed_array_read        ns     54.5      428        421       78.0      278     n/a     42.3         7.53       334           63.0     286        65.8     88.1       4.84
typed_array_write       ns     23.1      406        415       90.5      458     n/a     26.3         9.20       214           50.4     640        57.0     67.2       1.36
arguments_read          ns    161       3696       3740      221       1895     n/a    172          17.4       1494          132          n/a    276      234        24.0
arguments_strict_read   ns    154       3591       3617      217       1960     n/a    171          17.6       1126          127          n/a    241      200        25.6
global_read             ns     10.9      173        167       18.0       84.1   n/a      9.81        3.03        57.0          8.95    105        26.6     16.7       0.698
global_write            ns      6.84     240        259       15.8      128     n/a      6.84        6.06        69.8          6.62    140        14.4     15.5       0.815
global_write_strict     ns      6.85     319        297       15.8      125     n/a      6.83        6.05        71.0          6.76    162        14.7     20.9       0.852
local_destruct          ns     79.5      859        872      122       2078     n/a    111          85.3       1212          132      3960       191      186         7.11
global_destruct         ns     99.9     1161       1183      110       2096     n/a    103          98.5       1086          118      1329       172      196        12.9
global_destruct_strict  ns     99.3     1320       1306      109       2081     n/a    103          97.7       1083          119      1311       170      195        12.9
global_func_call        ns     31.6      303        300       67.1      238     n/a     17.8         3.05       293           27.9     225        59.0     68.7       0.465
func_call               ns     23.1      244        248       62.7      233     n/a     15.7        22.8        292           27.0     181        57.7     65.7       0.458
func_closure_call       ns     21.9      248        254       72.9      285     n/a     86.2        25.7        288           30.6     191        63.9     62.3       9.65
int_arith               µs      4.96      81.3       82.8      9.17      35.0   n/a      3.61        1.43        29.7          4.05     41.8       9.66     9.71      0.344
float_arith             µs      7.67     136        137        9.47      44.5   n/a      4.96        1.45        35.4          6.19     58.7      12.3     17.2       0.737
map_set_string          µs    108        421        419       97.8      526     n/a    122          95.9        514          143       472       133       56.5      22.4
map_set_int             µs     64.2      283        278       74.5      411     n/a     81.2        61.8        297           67.3    4621        79.0     55.6      13.9
map_set_bigint          µs    107        432        424      148           n/a  n/a    106          73.8        476           83.5    8814        85.3    110        73.6
map_delete              µs    137        455        456      106        682     n/a    135         108          512          158          n/a    130       59.8      25.2
weak_map_set            µs     61.8   131444     199410     2291        187     n/a     62.7        87.9        220           57.3        n/a     45.2     40.0      18.8
weak_map_delete         µs    118       3778       3762      137        544     n/a    200         191          478           89.5        n/a    110       83.8      35.6
array_for               ns    537       7241       7182      841       4108     n/a    431         154         3153          464      4992      1109     1252        96.6
array_for_in            µs      1.44      24.4       24.3      3.46      10.2   n/a      0.797       0.747       17.7          2.71     12.1       3.46     1.48      1.19
array_for_of            ns    784       6143       6169      831       5271     n/a    412         328         9986          844      4866      1368     2359       286
math_min                µs     13.9      111        141       24.0       76.1   n/a     13.5         1.47        82.2         15.8      84.7      16.2     16.9       0.277
regexp_ascii            µs    102        926        913      176        426     n/a    108         106          376          140      1161       115       46.0      30.0
regexp_utf16            µs    107        933        940      222        419     n/a    129         127          379          164      1095       130       48.1      30.7
regexp_replace          µs    123        920        963      285        480     n/a    156         122          671          245      5090       626       80.4      63.0
string_length           ns     13.0      335        341       18.1      106     n/a      9.31        2.92       130            9.89    110        27.1     27.1       2.04
string_build1           µs      6.91      77.7       76.7     28.9      126     n/a     13.9        14.4         35.8          9.87    109        12.1     10.9       2.23
string_build1x          µs      6.88      75.8       75.9     28.5      127     n/a     28.2        13.6         36.0          9.58    109        12.2     10.6       2.24
string_build2c          µs      7.38      75.0       76.6     29.1      197     n/a     13.7        14.4         36.7          9.51    125        14.1     10.4       2.23
string_build2           µs      7.00      76.2       76.6     28.7      129     n/a     28.0        13.7         92.3         11.4     121        37.8     11.0       2.26
string_build3           µs      7.39      87.2       87.8     23.4      131     n/a     27.8        24.1         96.8         26.3     116        27.3     11.6       2.25
string_build4           µs     27.9       81.6       82.7     33.5      136     n/a     28.9        13.6        105           35.0     122        39.2     11.0       2.25
string_build_large1     µs    181       1577       1586      558     136395     n/a    282         354         2228          198     26558       705      217       142
string_build_large2     µs    221       2057       1955      469     138025     n/a    561         492         2449          723     28497       714      253       148
string_concat           ns    262       1650       1669     1732       1891     n/a   1699        1717         2169          539      3520       615      192       166
string_array_join       ns    240       1584       1566      554        730     n/a    871         883         2047          324      1816       615      242       225
string_template         ns    115        692        700     1282       1514     n/a    391         557         1478          306      2850       358      247       130
int_to_string           ns     38.5      221        226       80.5      211     n/a     78.1        60.4        273           69.3     279        64.4     38.0      10.6
int_toString            ns     48.3      370        363      100        272     n/a     79.4        61.7        488           74.3     378        85.1     48.0      16.6
float_to_string         ns    136        486        502      246        259     n/a    188         163          866          150       893       412      128         0.339
float_toString          ns    145        478        474      262        319     n/a    165         139         1091          146      1024       422      136        91.1
float_toFixed           ns    199       1614       1582      432        450     n/a    209         171          714          197       707       194      238       182
float_toPrecision       ns    197        600        595     1535        544     n/a    214         173          804          232       750       225      176       124
float_toExponential     ns    192        574        568     1553        572     n/a    222         182          780          235       753       230      179       125
string_to_int           ns      9.43     113        119       50.6       55.6   n/a     15.2         1.39       153           47.6     160        57.5     14.2       3.54
string_to_float         ns     11.7      126        158       51.6       71.1   n/a     30.0         3.66       186           94.2     184        72.0     31.0      20.8
bigint32_arith          µs      8.28     201        188      118        178     n/a      7.43        1.41        86.3         32.6      99.8      18.0     20.3       3.63
bigint64_arith          µs     26.0      189        194      112        177     n/a      8.11        1.62       117           44.6     173        28.3     23.0      10.2
bigint256_arith         µs     54.3      204        202      150        192     n/a     78.6        60.2        216          101       295        60.2     36.2      31.4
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
| date | 2026-12-05T21:02:06+09:00 | 2026-12-05T21:05:55+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.4.0-alpha.0.20261205115421-e46756f09152 | v0.4.0-alpha.0.20261205115421-e46756f09152 |
| github.com/dop251/goja | v0.0.0-20261203221755-2444fb574d84 | v0.0.0-20261203221755-2444fb574d84 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.35.0 | v0.35.0 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 4.96 5.68 6.81 | 5.35 5.50 6.46 |
| load-end | 5.35 5.50 6.46 | 6.22 5.62 6.13 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
