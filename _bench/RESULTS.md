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
Richards      1.00    7.37   7.36  1.31    7.25     45.4   1.14        0.213        6.35         1.20      6.14  1.83     1.41       0.0535
DeltaBlue     1.00    7.70   7.58  1.58    7.32     62.3   1.25        0.197        7.76         1.68      7.87  2.14     2.13       0.0198
Encrypt       1.00   12.9   13.0   1.54    5.85     55.1   0.914       0.203        7.20         1.15       n/a  2.26     1.71       0.0390
Decrypt       1.00   11.3   10.1   1.18    4.57     43.5   0.721       0.156        5.54         0.893      n/a  1.48     1.30       0.0278
RayTrace      1.00   12.3   12.2   1.31   10.3      41.3   1.22        0.309        8.32         1.31     10.6   1.98     1.05       0.0408
Earley        1.00    7.93   7.90  1.18    5.42     43.0   1.23        0.686        6.55         1.44       n/a  1.91     0.750      0.0477
Boyer         1.00    9.70   9.83  1.17    6.85     54.2   0.912       0.453        7.68         0.941      n/a  1.71     0.979      0.0667
RegExp        1.00   21.2   10.7   1.07    6.03       n/a  0.699       0.530       11.2          1.39     28.1   7.05     0.582      0.213
Splay         1.00   18.5    6.15  1.04    4.00     28.4   0.897       0.673        3.82         0.778     4.52  1.23     0.799      0.138
NavierStokes  1.00   16.1   15.8   1.13    5.90     69.7   0.843       0.206        5.66         1.10     10.2   1.87     2.12       0.132
Geomean       1.00   11.7    9.67  1.24    6.15     47.7   0.962       0.314        6.76         1.16      9.33  2.06     1.18       0.0597
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                                       go-quickjs  modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja      Sobek    moejs   Paserati  otto      go-quickjs  JIT         quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.24      9.15     9.13    1.62     9.00      56.4     1.41        0.264        7.88         1.49      7.62     2.28    1.75       0.0665
DeltaBlue     ms      1.90     14.6     14.4     2.99    13.9      118       2.37        0.373       14.7          3.19     14.9      4.06    4.04       0.0376
Encrypt       ms      1.90     24.5     24.7     2.93    11.1      105       1.74        0.387       13.7          2.19       n/a     4.31    3.26       0.0742
Decrypt       ms     46.1     518      465      54.3    210       2004      33.2         7.18       255           41.1        n/a    68.1    59.7        1.28
RayTrace      ms     10.7     132      130      14.0    110        441      13.0         3.30        88.9         14.0     113       21.2    11.3        0.436
Earley        ms      2.02     16.0     15.9     2.39    10.9       86.8     2.49        1.38        13.2          2.91       n/a     3.84    1.51       0.0961
Boyer         ms     31.6     306      310      37.1    216       1709      28.8        14.3        242           29.7        n/a    53.9    30.9        2.10
RegExp        ms     20.1     425      214      21.5    121           n/a   14.0        10.6        224           27.9     563      141      11.7        4.27
Splay         µs    866     16000     5321     896     3464      24538     777         582         3309          673      3913     1062     692        119
NavierStokes  ms     23.5     377      371      26.6    138       1635      19.8         4.84       133           25.7     239       44.0    49.6        3.09
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                                     go-quickjs  modernc.org/                   QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  go-quickjs  JIT         quickjs       BeastJS  QJS     (C)      --jitless  v8go
empty_loop              1.00     17.0     17.1    1.88     8.69    n/a   0.553       0.582        5.86         0.985      8.68   1.75     2.42      0.227
empty_down_loop         1.00     16.9     17.9    1.91    10.2     n/a   0.443       0.585        5.87         0.981      8.39   1.74     2.19      0.229
empty_down_loop2        1.00     18.8     19.6    1.75     9.69    n/a   1.73        0.551        7.51         1.44      13.2    2.14     2.48      0.215
empty_do_loop           1.00     18.3     17.6    1.76    10.5     n/a   0.416       0.545        6.54         0.897      8.08   2.14     2.07      0.220
date_now                1.00      3.12     3.12   0.938    2.09    n/a   1.02        0.928        2.54         1.08       3.83   0.596    0.782     0.650
date_parse              1.00      2.49     2.51   1.60      n/a    n/a   2.13        2.12         8.08         1.12       6.08   2.23     2.92      2.79
prop_read               1.00     15.5     15.7    1.46    10.3     n/a   0.777       0.243        7.01         0.959      9.69   2.22     1.69      0.0888
prop_write              1.00     16.3     16.9    1.08    11.2     n/a   0.684       0.224        6.78         1.02      11.0    1.89     1.90      0.107
prop_update             1.00     15.6     15.6    1.64    10.4     n/a   0.397       0.0908       7.66         1.14      13.7    1.98    27.2       0.123
prop_create             1.00     10.3     11.7    2.18    11.9     n/a   1.82        1.28         6.52         1.42      10.2    2.11     0.882     0.347
prop_clone              1.00     27.0     27.2    1.40    10.9     n/a   0.768       0.851       21.0          2.86      16.3    5.62     0.192     0.156
prop_delete             1.00     11.9     11.9    2.90    21.6     n/a   1.85        2.71        12.1          2.06       7.71   2.46     1.40      0.899
array_read              1.00     14.4     14.3    1.91     8.23    n/a   0.781       0.256        5.80         0.841      9.88   2.07     2.54      0.164
array_write             1.00     11.4     11.4    1.22    10.6     n/a   0.686       0.356        6.84         1.09      31.5    1.59     3.07      0.0672
array_update            1.00     15.5     17.8    2.54    10.1     n/a   0.505       0.417        6.62         1.95      20.0    2.43     4.14      0.112
array_prop_create       1.00     18.1     18.8    3.35     7.14    n/a   1.20        0.891        3.84         1.23      13.0    1.70     2.35      0.270
array_slice             1.00     54.5     54.5    4.06    17.5     n/a   3.68        3.63        87.6          1.82      39.8   14.9      0.165     0.122
array_length_read       1.00     16.0     16.2    1.53     8.65    n/a   0.900       0.255        6.86         1.00       9.90   2.65     1.84      0.335
array_length_decr       1.00     16.8     18.6    8.30     8.29    n/a   1.03        0.836       15.8          2.03      11.9    2.98     3.62      2.43
array_hole_length_decr  1.00      7.40     8.09   3.60     7.19    n/a   0.443       0.355        9.26         2.77       8.35   2.81     1.59      1.08
array_push              1.00     10.5     10.1    1.42     7.95    n/a   0.753       0.349        5.66         0.808      7.15   1.29     0.833     0.103
array_pop               1.00     12.3     12.4    4.65    13.0     n/a   1.54        0.472       21.7          2.44      11.1    3.36     1.33      0.195
typed_array_read        1.00      8.24     8.40   1.57     5.46    n/a   0.781       0.179        6.60         1.50       5.88   1.34     1.68      0.0944
typed_array_write       1.00      8.16     7.08   1.23     6.03    n/a   0.344       0.119        2.74         0.657      7.96   0.708    0.970     0.0223
arguments_read          1.00     25.2     26.0    1.42    13.1     n/a   1.14        0.115        9.97         0.855       n/a   1.87     1.38      0.216
arguments_strict_read   1.00     24.4     24.0    1.44    12.5     n/a   1.13        0.114        7.44         0.854       n/a   1.53     1.34      0.213
global_read             1.00     13.4     14.4    1.49     6.83    n/a   0.826       0.249        5.35         0.890     10.2    2.45     1.38      0.0578
global_write            1.00     34.2     30.8    2.05    16.6     n/a   0.895       0.781        9.32         0.861     24.5    2.63     2.00      0.120
global_write_strict     1.00     44.1     42.0    2.07    16.0     n/a   1.24        0.790       10.5          1.50      18.2    1.91     2.04      0.107
local_destruct          1.00     10.2     11.6    1.86    25.2     n/a   1.33        0.981       14.0          1.89      48.9    2.19     4.02      0.120
global_destruct         1.00     12.1     12.0    1.10    20.6     n/a   1.01        1.01        11.0          1.18      13.0    1.77     1.91      0.134
global_destruct_strict  1.00     13.1     20.9    1.11    20.8     n/a   1.00        0.964       10.5          1.54      12.9    1.66     1.93      0.126
global_func_call        1.00      8.91     8.48   1.86     7.72    n/a   0.577       0.0988       9.42         0.832      6.26   1.66     1.91      0.0123
func_call               1.00     10.3     12.4    2.82    10.0     n/a   0.638       0.976       12.1          1.15       7.56   2.46     2.91      0.0203
func_closure_call       1.00     10.8     10.6    3.06    11.5     n/a   3.56        1.09        15.2          1.39       7.79   2.55     2.54      0.415
int_arith               1.00     13.8     13.2    1.31     5.77    n/a   0.616       0.232        4.88         0.692      6.94   1.61     1.65      0.0565
float_arith             1.00     18.2     18.1    1.29     6.14    n/a   0.707       0.198        4.74         0.827      7.96   1.67     2.32      0.0987
map_set_string          1.00      4.12     4.08   0.963    5.13    n/a   1.18        0.934        5.04         1.35       4.71   1.28     0.593     0.151
map_set_int             1.00      3.30     3.37   0.931    5.22    n/a   0.969       0.747        3.59         0.820     55.5    0.970    0.661     0.168
map_set_bigint          1.00      4.32     4.36   1.50      n/a    n/a   1.08        0.718        5.03         0.876    117      0.887    1.16      0.745
map_delete              1.00      3.67     4.06   1.20    19.2     n/a   1.48        0.846        3.93         2.62        n/a   0.945    0.667     0.188
weak_map_set            1.00   1956     2942     36.4      3.14    n/a   1.19        1.71         3.69         0.874       n/a   0.774    0.667     0.331
weak_map_delete         1.00     32.0     39.7    1.22     5.81    n/a   2.06        1.91         4.53         0.837       n/a   0.917    0.723     0.346
array_for               1.00     15.0     25.5    3.71     8.99    n/a   0.831       0.283        7.34         0.933      9.13   2.18     2.43      0.200
array_for_in            1.00     15.1     17.4    2.63     6.56    n/a   0.534       0.503       17.1          2.72       7.64   2.14     0.941     0.741
array_for_of            1.00      7.76     7.79   1.09     6.74    n/a   0.507       0.371       13.1          1.10       6.26   1.87     2.98      0.362
math_min                1.00      8.05     7.80   1.75     5.42    n/a   0.984       0.105        5.73         1.18       6.10   1.17     1.22      0.0202
regexp_ascii            1.00      8.63     8.97   1.72     4.06    n/a   1.03        1.03         3.49         1.35       9.62   1.06     0.450     0.293
regexp_utf16            1.00      8.49     8.54   1.99     3.68    n/a   1.16        1.12         3.46         1.50       9.65   1.16     0.418     0.285
regexp_replace          1.00      7.57     7.57   2.37     4.03    n/a   1.32        1.02         5.61         2.08      42.2    5.00     0.665     0.517
string_length           1.00     24.4     24.2    1.29     7.59    n/a   0.693       0.199        9.55         0.712      7.87   1.94     1.96      0.197
string_build1           1.00     10.6     10.7    3.99    18.0     n/a   2.07        1.94         5.10         1.34      15.3    1.73     1.52      0.313
string_build1x          1.00     10.4     11.0    4.04    17.6     n/a   3.78        1.92         5.05         1.33      15.5    1.72     1.49      0.316
string_build2c          1.00      9.72    10.1    3.70    33.0     n/a   1.75        1.82         4.77         1.25      16.5    1.85     1.37      0.295
string_build2           1.00     10.6     10.7    4.20    18.0     n/a   3.84        1.90        12.6          1.73      16.3    5.19     1.50      0.311
string_build3           1.00     12.0     11.8    3.32    17.3     n/a   3.65        3.24        13.5          3.72      15.9    3.65     1.60      0.307
string_build4           1.00      3.04     3.01   1.14     4.89    n/a   1.04        0.500        3.91         1.32       4.51   1.46     0.405     0.0859
string_build_large1     1.00      9.14     9.37   3.24   770       n/a   1.64        1.99        13.1          1.14     156      4.15     1.29      0.876
string_build_large2     1.00      8.83     9.02   2.26   632       n/a   2.57        2.24        11.2          3.43     140      3.39     1.18      0.699
string_concat           1.00      7.50     7.57   7.24     8.09    n/a   7.42        7.77         9.50         2.45      15.5    2.70     0.871     0.747
string_array_join       1.00      6.72     6.27   2.26     3.01    n/a   3.65        3.66         8.37         1.41       7.51   2.56     1.04      0.966
string_template         1.00      4.27     4.14   7.66     9.05    n/a   2.34        3.35         8.84         1.83      16.8    2.16     1.50      0.779
int_to_string           1.00      6.10     6.21   2.15     5.73    n/a   2.13        1.61         7.56         1.79       7.45   1.70     1.03      0.277
int_toString            1.00      6.91     7.00   1.94     5.33    n/a   1.53        1.19         9.42         1.43       7.32   1.64     0.931     0.321
float_to_string         1.00      3.52     3.42   1.83     1.83    n/a   1.37        1.16         6.60         1.12       6.82   3.06     0.950     0.632
float_toString          1.00      3.15     3.20   1.77     2.14    n/a   1.10        0.946        7.49         1.01       6.96   2.93     0.929     0.623
float_toFixed           1.00      7.73     7.73   3.23     2.41    n/a   1.08        0.854        3.60         1.01       3.61   0.952    1.17      0.905
float_toPrecision       1.00      2.84     2.87   7.35     2.63    n/a   1.02        0.820        3.88         1.15       3.72   1.13     0.842     0.608
float_toExponential     1.00      2.76     2.76   7.52     2.71    n/a   1.07        0.871        3.77         1.14       3.83   1.12     0.849     0.591
string_to_int           1.00     16.5     17.6    7.40     8.23    n/a   2.22        0.200       22.0          6.87      23.1    8.38     2.04      0.519
string_to_float         1.00     11.7     15.2    4.78     6.69    n/a   2.79        0.318       17.4          8.78      16.9    6.72     3.02      2.07
bigint32_arith          1.00     23.1     23.8   13.8     21.3     n/a   0.839       0.172       10.5          4.11      16.3    2.18     2.43      0.348
bigint64_arith          1.00      7.72     8.00   4.54     7.24    n/a   0.298       0.0668       4.77         2.01       7.13   1.08     0.947     0.397
bigint256_arith         1.00      3.89     3.89   2.35     3.62    n/a   1.47        1.11         4.05         1.94       5.61   1.11     0.699     0.438
Geomean                 1.00     11.0     11.5    2.34     9.11    n/a   1.14        0.650        7.48         1.39      11.7    1.97     1.39      0.251
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                                  go-quickjs  modernc.org/                     QuickJS   v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  go-quickjs  JIT         quickjs       BeastJS  QJS       (C)       --jitless  v8go
empty_loop              ns      2.39      40.7       41.0      4.49      20.8   n/a      1.32        1.39        14.0          2.36     20.8       4.18     5.80      0.543
empty_down_loop         ns      2.37      40.0       42.3      4.53      24.2   n/a      1.05        1.39        13.9          2.33     19.9       4.12     5.20      0.544
empty_down_loop2        ns      2.50      46.9       49.0      4.38      24.2   n/a      4.32        1.38        18.8          3.60     33.1       5.35     6.19      0.537
empty_do_loop           ns      2.54      46.6       44.7      4.47      26.8   n/a      1.06        1.39        16.6          2.28     20.5       5.45     5.26      0.559
date_now                ns     38.4      120        120       36.0       80.0   n/a     39.1        35.6         97.3         41.3     147        22.9     30.0      24.9
date_parse              µs      1.37       3.42       3.44     2.19        n/a  n/a      2.92        2.91        11.1          1.53      8.34      3.06     4.00      3.83
prop_read               ns     12.5      193        196       18.2      129     n/a      9.68        3.03        87.3         11.9     121        27.7     21.0       1.11
prop_write              ns      8.82     144        149        9.56      98.7   n/a      6.04        1.97        59.8          9.00     96.7      16.7     16.8       0.948
prop_update             ns     17.4      271        272       28.4      180     n/a      6.90        1.58       133           19.8     238        34.5    472         2.15
prop_create             ns    263       2703       3063      572       3131     n/a    478         336         1712          374      2692       554      232        91.3
prop_clone              ns    137       3702       3721      191       1492     n/a    105         116         2871          392      2236       769       26.4      21.3
prop_delete             ns    467       5558       5578     1352      10068     n/a    861        1265         5667          961      3598      1150      652       420
array_read              ns     29.4      424        419       56.0      242     n/a     23.0         7.53       170           24.7     290        60.9     74.6       4.83
array_write             ns     19.9      226        227       24.3      210     n/a     13.7         7.09       136           21.7     628        31.7     61.1       1.34
array_update            ns     31.6      489        564       80.2      318     n/a     16.0        13.2        209           61.6     631        77.0    131         3.54
array_prop_create       µs      6.96     126        131       23.3       49.7   n/a      8.38        6.20        26.7          8.54     90.3      11.8     16.4       1.88
array_slice             ns    681      37117      37153     2765      11956     n/a   2509        2476        59658         1239     27089     10158      112        83.0
array_length_read       ns     11.8      189        191       18.0      102     n/a     10.6         3.00        80.8         11.8     117        31.2     21.7       3.96
array_length_decr       µs      7.20     121        134       59.8       59.7   n/a      7.42        6.02       114           14.6      85.9      21.5     26.1      17.5
array_hole_length_decr  µs     16.4      121        133       59.1      118     n/a      7.26        5.82       152           45.4     137        46.0     26.1      17.6
array_push              µs      8.98      94.7       90.5     12.7       71.3   n/a      6.76        3.13        50.9          7.25     64.2      11.5      7.48      0.922
array_pop               µs      6.12      75.0       75.6     28.5       79.3   n/a      9.45        2.89       133           14.9      68.0      20.5      8.14      1.19
typed_array_read        ns     50.3      415        423       79.0      275     n/a     39.3         9.01       332           75.3     296        67.6     84.5       4.75
typed_array_write       ns     77.8      635        551       95.6      469     n/a     26.8         9.27       214           51.1     619        55.1     75.5       1.74
arguments_read          ns    149       3756       3867      212       1950     n/a    170          17.1       1485          127          n/a    278      205        32.2
arguments_strict_read   ns    152       3699       3636      218       1893     n/a    171          17.3       1128          129          n/a    232      203        32.3
global_read             ns     12.1      163        175       18.1       82.9   n/a     10.0         3.03        64.9         10.8     123        29.7     16.8       0.702
global_write            ns      7.71     264        238       15.8      128     n/a      6.90        6.02        71.8          6.63    189        20.2     15.4       0.927
global_write_strict     ns      7.62     336        320       15.8      122     n/a      9.48        6.02        79.7         11.5     138        14.5     15.5       0.813
local_destruct          ns     85.4      868        987      159       2151     n/a    113          83.8       1194          162      4178       187      344        10.2
global_destruct         ns     98.9     1192       1186      109       2042     n/a     99.4       100         1093          117      1288       175      189        13.3
global_destruct_strict  ns    102       1326       2126      113       2117     n/a    102          98.0       1063          156      1313       169      196        12.8
global_func_call        ns     36.1      321        306       67.2      278     n/a     20.8         3.56       340           30.0     226        60.0     68.9       0.445
func_call               ns     23.5      242        291       66.3      235     n/a     15.0        22.9        284           27.1     178        57.9     68.5       0.477
func_closure_call       ns     24.1      261        255       74.0      277     n/a     86.0        26.3        367           33.5     188        61.6     61.4      10.0
int_arith               µs      6.03      83.2       79.7      7.92      34.8   n/a      3.71        1.40        29.5          4.18     41.9       9.71     9.93      0.341
float_arith             µs      7.26     132        132        9.39      44.6   n/a      5.14        1.44        34.4          6.01     57.8      12.1     16.9       0.717
map_set_string          µs    101        417        413       97.5      519     n/a    119          94.5        510          137       477       130       60.1      15.3
map_set_int             µs     82.6      272        278       76.9      431     n/a     80.0        61.7        297           67.7    4584        80.1     54.6      13.8
map_set_bigint          µs     95.4      412        416      143           n/a  n/a    103          68.4        479           83.5   11125        84.5    111        71.0
map_delete              µs    135        495        548      162       2586     n/a    200         114          530          354          n/a    128       90.1      25.4
weak_map_set            µs     58.3   114001     171431     2122        183     n/a     69.4        99.8        215           50.9        n/a     45.1     38.9      19.3
weak_map_delete         µs    117       3733       4623      142        677     n/a    240         223          528           97.5        n/a    107       84.2      40.3
array_for               ns    531       7975      13565     1969       4773     n/a    441         150         3900          495      4850      1158     1291       106
array_for_in            µs      1.60      24.2       27.8      4.21      10.5   n/a      0.855       0.805       27.4          4.36     12.2       3.43     1.51      1.19
array_for_of            ns    764       5930       5958      834       5155     n/a    388         284        10017          840      4785      1427     2281       276
math_min                µs     13.7      110        107       24.0       74.3   n/a     13.5         1.43        78.5         16.2      83.7      16.1     16.8       0.277
regexp_ascii            µs    104        895        931      179        421     n/a    106         107          362          140       998       110       46.7      30.4
regexp_utf16            µs    110        937        942      219        406     n/a    128         124          382          166      1065       128       46.1      31.4
regexp_replace          µs    119        900        901      282        480     n/a    157         121          667          248      5014       595       79.0      61.5
string_length           ns     13.7      333        331       17.6      104     n/a      9.47        2.72       131            9.73    108        26.6     26.8       2.70
string_build1           µs      7.03      74.4       75.3     28.1      126     n/a     14.6        13.6         35.8          9.43    108        12.2     10.7       2.20
string_build1x          µs      7.11      74.3       78.0     28.7      125     n/a     26.9        13.6         35.9          9.45    110        12.2     10.6       2.24
string_build2c          µs      7.61      73.9       76.8     28.1      251     n/a     13.3        13.9         36.3          9.48    126        14.1     10.4       2.24
string_build2           µs      7.10      75.5       76.1     29.8      127     n/a     27.2        13.5         89.3         12.3     116        36.8     10.7       2.21
string_build3           µs      7.27      87.2       85.8     24.2      125     n/a     26.5        23.6         98.3         27.1     116        26.6     11.6       2.23
string_build4           µs     26.7       81.2       80.4     30.3      131     n/a     27.7        13.3        104           35.1     120        39.0     10.8       2.29
string_build_large1     µs    168       1537       1577      546     129590     n/a    275         334         2199          192     26323       699      218       147
string_build_large2     µs    207       1823       1863      466     130604     n/a    531         462         2323          708     28911       700      243       144
string_concat           ns    222       1666       1681     1607       1795     n/a   1648        1725         2109          544      3438       600      193       166
string_array_join       ns    237       1595       1487      536        714     n/a    867         868         1987          334      1782       607      246       229
string_template         ns    166        707        686     1269       1499     n/a    388         555         1465          303      2776       357      249       129
int_to_string           ns     36.4      222        226       78.4      209     n/a     77.7        58.6        275           65.1     272        61.8     37.5      10.1
int_toString            ns     50.8      351        355       98.7      271     n/a     77.7        60.5        478           72.7     372        83.3     47.3      16.3
float_to_string         ns    134        470        457      245        244     n/a    183         156          882          149       911       409      127        84.5
float_toString          ns    145        458        464      257        310     n/a    160         137         1088          146      1011       425      135        90.5
float_toFixed           ns    198       1534       1534      641        478     n/a    214         169          714          200       717       189      232       180
float_toPrecision       ns    203        576        581     1490        532     n/a    206         166          786          234       754       228      171       123
float_toExponential     ns    204        563        564     1537        553     n/a    220         178          771          233       783       229      173       121
string_to_int           ns      6.80     112        120       50.3       56.0   n/a     15.1         1.36       150           46.7     157        57.0     13.9       3.53
string_to_float         ns     10.4      122        158       49.8       69.7   n/a     29.1         3.31       181           91.4     176        70.0     31.4      21.5
bigint32_arith          µs      8.16     189        194      113        174     n/a      6.84        1.40        86.0         33.5     133        17.8     19.8       2.84
bigint64_arith          µs     23.9      185        191      109        173     n/a      7.13        1.60       114           48.1     171        25.8     22.6       9.49
bigint256_arith         µs     51.8      201        202      122        187     n/a     76.3        57.5        210          100       290        57.7     36.2      22.7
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
| date | 2026-12-01T19:03:34+09:00 | 2026-12-01T19:07:27+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.3.0-alpha.0.20261201100034-dbe0a9cbca1c | v0.3.0-alpha.0.20261201100034-dbe0a9cbca1c |
| github.com/dop251/goja | v0.0.0-20261127213540-516d13cfa287 | v0.0.0-20261127213540-516d13cfa287 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/nooga/paserati | v0.10.1 | v0.10.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| github.com/go-quickjs/go-quickjs | v0.46.0 | v0.46.0 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.33.10 | v0.33.10 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 5.34 7.38 7.98 | 7.52 6.68 7.45 |
| load-end | 7.52 6.68 7.45 | 4.12 4.94 6.31 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
