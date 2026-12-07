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
                                                           go-quickjs     go-quickjs  modernc.org/                  QuickJS  v8go           v8go
Benchmark     Ekuma  goja   Sobek  moejs  Paserati  otto   (interpreter)  (JIT)       quickjs       BeastJS  QJS    (C)      (interpreter)  (JIT)
Richards      1.00    5.90   6.38  0.941   5.18     38.5   0.813          0.157        2.83         1.08      6.77   1.31    0.975          0.0381
DeltaBlue     1.00    7.26   7.03  1.49    6.92     58.5   1.16           0.182        5.50         1.56      6.56   2.83    1.49           0.0182
Encrypt       1.00   13.8   16.0   1.66    6.26     60.1   0.962          0.218        3.72         1.23       n/a   2.07    1.85           0.0413
Decrypt       1.00   17.5   15.8   1.66    6.38     61.4   0.985          0.260        3.61         1.24       n/a   2.08    2.38           0.0395
RayTrace      1.00   15.1   15.3   1.72   11.7      49.7   1.66           0.427        5.45         1.71     11.3    2.65    2.06           0.0419
Earley        1.00    7.81   7.81  1.19    5.08     42.0   1.18           0.660        3.38         1.83       n/a   1.90    0.726          0.0521
Boyer         1.00   10.2   10.5   1.20    6.76     56.3   0.925          0.458        3.62         0.948      n/a   1.75    1.01           0.0667
RegExp        1.00   16.6   17.0   1.71   10.2        n/a  1.12           0.897       13.6          1.96     75.1   11.2     0.919          0.335
Splay         1.00   11.4    6.96  1.23    4.28     33.5   0.989          0.743        2.69         0.872     6.36   1.56    0.805          0.146
NavierStokes  1.00   16.9   22.0   1.26    6.45     74.9   0.890          0.226        4.30         1.14     11.2    2.02    2.16           0.134
Geomean       1.00   11.5   11.4   1.38    6.62     51.3   1.05           0.355        4.31         1.31     11.8    2.34    1.31           0.0636
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                        go-quickjs     go-quickjs  modernc.org/                    QuickJS  v8go           v8go
Benchmark     Unit  Ekuma   goja    Sobek   moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      (interpreter)  (JIT)
Richards      ms      1.77    10.5    11.3    1.67     9.19      68.4     1.44           0.279        5.02         1.91     12.0      2.33    1.73           0.0676
DeltaBlue     ms      2.07    15.1    14.6    3.09    14.3      121       2.40           0.377       11.4          3.24     13.6      5.87    3.08           0.0377
Encrypt       ms      1.81    25.0    28.9    3.00    11.3      109       1.74           0.393        6.73         2.22       n/a     3.73    3.34           0.0746
Decrypt       ms     33.3    583     525     55.3    212       2043      32.8            8.67       120           41.4        n/a    69.3    79.1            1.31
RayTrace      ms      8.76   133     134     15.1    102        435      14.6            3.74        47.8         15.0      99.4     23.2    18.0            0.367
Earley        ms      2.22    17.3    17.3    2.65    11.3       93.2     2.62           1.46         7.49         4.07       n/a     4.21    1.61           0.116
Boyer         ms     31.7    324     334     38.1    214       1784      29.3           14.5        115           30.1        n/a    55.6    31.9            2.11
RegExp        ms     13.2    220     225     22.6    136           n/a   14.8           11.9        180           25.9     994      148      12.2            4.43
Splay         µs    796     9057    5540    980     3407      26634     787            591         2139          694      5059     1241     641            116
NavierStokes  ms     22.4    378     492     28.2    144       1676      19.9            5.04        96.1         25.5     251       45.2    48.4            3.00
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS  v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      (interpreter)  (JIT)
empty_loop              1.00     14.4     11.7    1.26     8.94    n/a   0.327           0.376       4.82         0.667      7.63   1.20    1.61           0.162
empty_down_loop         1.00     21.4     75.5    6.92    14.0     n/a   0.516           0.565       5.43         0.937      8.17   1.64    2.06           0.217
empty_down_loop2        1.00     24.5     33.1    1.84    11.6     n/a   1.72            0.535      10.0          2.03      21.2    2.60    2.63           0.225
empty_do_loop           1.00     22.1     19.6    1.91    11.1     n/a   0.447           0.581       5.77         1.02       8.53   2.22    1.99           0.228
date_now                1.00      3.16     3.01   0.881    2.00    n/a   0.964           0.908       2.03         1.07       4.77   0.642   0.783          0.651
date_parse              1.00      1.52     1.54   0.935     n/a    n/a   1.24            1.23        3.34         0.649      3.59   1.32    1.68           1.60
prop_read               1.00     18.4     16.4    1.73    10.9     n/a   0.980           0.250       5.19         1.05      10.0    2.25    1.83           0.108
prop_write              1.00     15.8     16.5    1.09    11.8     n/a   0.868           0.224       5.46         0.994     10.6    1.86    1.87           0.0604
prop_update             1.00     26.8     35.0    2.22    12.9     n/a   0.507           0.115       8.31         2.42      18.8    2.02    2.92           0.116
prop_create             1.00     10.6     10.4    2.29    12.5     n/a   1.92            2.26        6.55         1.45      10.9    2.29    0.881          0.359
prop_clone              1.00     27.8     27.8    1.39    11.3     n/a   0.800           0.874      10.3          2.79      16.3    5.64    0.194          0.149
prop_delete             1.00     10.5     10.4    2.16    15.1     n/a   1.38            2.89        5.39         1.93       8.59   2.18    0.929          0.750
array_read              1.00     14.4     14.6    1.95     8.46    n/a   0.804           0.267       4.93         0.907     10.2    2.18    2.72           0.165
array_write             1.00     11.6     11.6    1.24    10.9     n/a   0.718           0.364       5.69         1.09      31.6    1.61    3.90           0.0694
array_update            1.00     15.8     17.6    2.44     9.87    n/a   0.492           0.376       5.17         1.71      18.3    1.93    3.93           0.0972
array_prop_create       1.00     16.7     16.2    3.29     7.08    n/a   1.18            0.897       3.84         1.22      13.4    1.74    1.98           0.276
array_slice             1.00     54.3     54.0    3.86    18.4     n/a   3.59            3.60       31.0          1.80      38.6   15.4     0.169          0.130
array_length_read       1.00     15.4     15.8    1.53     8.66    n/a   0.886           0.252       6.65         0.996      9.73   2.22    1.78           0.250
array_length_decr       1.00     19.6     16.9   10.5      8.68    n/a   1.05            0.872       8.55         2.05      12.2    3.11    3.61           2.49
array_hole_length_decr  1.00      6.94     8.17   3.58    39.4     n/a   0.732           0.991       4.77         2.70       7.32   2.30    1.30           0.963
array_push              1.00     12.0     12.9    1.78     9.11    n/a   0.903           0.415       5.01         0.907      8.52   2.14    0.986          0.123
array_pop               1.00     12.5     11.8    4.50    12.5     n/a   1.46            0.451      11.1          2.30      11.5    3.12    1.33           0.190
typed_array_read        1.00      7.63     7.79   1.42     5.04    n/a   0.975           0.161       2.85         1.17       5.23   1.16    1.54           0.0850
typed_array_write       1.00     17.8     17.2    3.73    20.2     n/a   1.09            0.384       6.02         2.52      30.2    2.63    3.03           0.0569
arguments_read          1.00     24.0     23.2    1.26    12.8     n/a   0.996           0.105       5.11         0.985       n/a   1.68    1.22           0.144
arguments_strict_read   1.00     22.5     22.9    1.41    11.8     n/a   1.10            0.114       3.59         0.860       n/a   1.53    1.21           0.204
global_read             1.00     16.7     16.2    1.48     6.45    n/a   0.808           0.242       3.74         0.723      8.31   2.15    1.47           0.0576
global_write            1.00     37.6     38.7    2.44    20.3     n/a   1.07            0.929       8.04         1.03      21.8    2.29    2.34           0.124
global_write_strict     1.00     50.1     43.3    2.42    19.2     n/a   1.06            0.903       8.79         1.04      42.6    2.22    2.35           0.125
local_destruct          1.00     11.0     12.7    1.64    27.7     n/a   1.47            1.16        7.82         1.82      50.4    2.44    2.40           0.0938
global_destruct         1.00     11.2     10.0    0.997   22.3     n/a   2.04            1.55       10.4          1.12      12.1    2.35    1.72           0.113
global_destruct_strict  1.00     13.9     15.0    1.21    25.2     n/a   1.10            1.02        5.60         1.27      15.0    1.88    2.14           0.134
global_func_call        1.00      9.43    13.6    2.32     7.77    n/a   0.544           0.0949      5.57         0.868      6.81   1.83    2.24           0.0142
func_call               1.00     10.4     10.6    2.66    10.4     n/a   0.668           1.17        7.68         1.55       9.87   2.77    2.98           0.0196
func_closure_call       1.00     10.7     10.5    3.16    19.2     n/a   3.58            1.10        7.66         1.30       8.22   2.64    2.69           0.410
int_arith               1.00     18.0     18.5    1.72     7.76    n/a   0.830           0.323       5.83         0.861      9.76   2.09    2.04           0.0770
float_arith             1.00     18.9     19.3    1.33     6.33    n/a   0.710           0.205       4.55         0.897      8.39   1.76    2.45           0.104
map_set_string          1.00      3.65     3.64   0.850    4.51    n/a   0.991           1.46        3.27         1.16       3.96   1.09    0.481          0.184
map_set_int             1.00      3.81     3.90   1.03     5.58    n/a   1.13            0.867       3.16         0.930     73.5    1.08    0.764          0.189
map_set_bigint          1.00      3.84     4.14   1.31      n/a    n/a   0.978           0.638       2.78         0.744     76.4    0.778   1.05           0.665
map_delete              1.00      3.03     3.00   0.696    4.48    n/a   0.936           0.722       2.54         1.10        n/a   0.885   0.396          0.168
weak_map_set            1.00   3270     3145     34.0      3.14    n/a   1.53            1.28        2.39         0.903       n/a   0.758   0.782          0.287
weak_map_delete         1.00     29.5     22.5    0.960    3.35    n/a   1.40            1.07        1.68         0.481       n/a   0.611   0.446          0.188
array_for               1.00     12.0     39.1    1.75     7.31    n/a   0.879           0.311       4.97         0.817      8.08   1.80    2.02           0.169
array_for_in            1.00     16.2     15.9    2.21     6.29    n/a   0.518           0.484       5.36         1.78       7.88   2.26    0.939          0.773
array_for_of            1.00      7.83     8.08   1.59     9.72    n/a   0.539           0.383       5.74         1.08       8.16   2.01    3.13           0.458
math_min                1.00      8.41     8.28   1.93     5.98    n/a   1.07            0.112       5.53         1.31       6.77   1.28    1.35           0.0210
regexp_ascii            1.00      8.83    10.0    1.65     4.07    n/a   1.04            1.03        2.46         1.35      10.0    1.11    0.419          0.256
regexp_utf16            1.00      8.80     8.74   2.03     3.77    n/a   1.16            1.52        3.02         1.78      13.5    1.40    0.375          0.247
regexp_replace          1.00      6.98     6.99   2.18     3.68    n/a   1.21            0.955       3.39         1.93      38.8    4.64    0.608          0.472
string_length           1.00     27.3     26.4    1.42     8.38    n/a   0.731           0.233       6.43         0.782      8.81   2.16    2.15           0.162
string_build1           1.00     11.0     11.0    5.84    24.4     n/a   2.63            3.58        7.07         1.42      16.0    1.79    1.59           0.331
string_build1x          1.00     10.7     10.7    4.28    17.8     n/a   4.09            2.03        4.57         1.35      15.5    2.42    1.76           0.322
string_build2c          1.00     10.5     10.4    4.23    27.2     n/a   1.90            1.96        4.32         1.28      17.6    1.91    1.45           0.302
string_build2           1.00      9.36     9.42   3.37    14.8     n/a   3.30            1.59        7.87         2.63      15.2    4.70    1.31           0.285
string_build3           1.00     10.2     10.6    2.81    15.1     n/a   3.16            2.77        6.75         3.08      13.7    3.18    1.46           0.263
string_build4           1.00      2.03     2.13   0.760    3.38    n/a   0.739           0.346       1.63         0.859      3.03   0.979   0.273          0.0559
string_build_large1     1.00      9.22     9.15   3.28   791       n/a   1.71            1.98        8.35         1.15     157      4.15    1.27           0.849
string_build_large2     1.00      9.02     9.03   2.24   694       n/a   2.66            2.29        6.95         3.45     134      3.45    1.22           0.685
string_concat           1.00      7.78     7.69   7.15     7.89    n/a   7.55            7.93        4.47         2.42      15.8    2.74    0.909          0.761
string_array_join       1.00      6.38     6.38   2.29     5.69    n/a   3.56            3.62        3.51         1.34       7.43   2.50    0.980          0.917
string_template         1.00      6.09     6.00  10.9     12.8     n/a   3.35            4.82        6.46         2.61      23.8    3.05    2.16           1.12
int_to_string           1.00      6.03     6.06   2.16     5.67    n/a   2.28            1.60        4.47         1.77       7.36   1.71    1.01           0.274
int_toString            1.00      7.05     7.07   1.97     5.51    n/a   1.56            1.25        5.75         1.52       7.52   1.73    0.944          0.313
float_to_string         1.00      3.35     3.38   1.75     1.73    n/a   1.59            1.17        4.66         1.06       6.31   3.02    0.889          0.00235
float_toString          1.00      3.19     3.41   1.75     2.16    n/a   1.15            0.960       5.31         1.04       7.06   2.82    0.944          0.620
float_toFixed           1.00      7.93     9.90   2.36     2.81    n/a   1.31           56.1         3.00         1.30       3.56   0.964   1.29           0.914
float_toPrecision       1.00      2.95     2.98   7.67     2.73    n/a   1.02            0.863       2.71         1.18       3.72   1.20    0.856          0.644
float_toExponential     1.00      2.87     2.91   7.70     3.82    n/a   2.33            0.936       2.89         1.20       3.88   1.19    0.889          0.639
string_to_int           1.00     11.5     11.3    4.62     5.39    n/a   1.40            0.128      11.3          4.86      15.8    5.48    1.35           0.342
string_to_float         1.00     10.5     13.2    4.14     6.05    n/a   2.56            0.303      13.3          8.05      15.2    6.03    2.73           1.72
bigint32_arith          1.00     24.6     25.8   15.8     24.8     n/a   1.00            0.192      16.0          5.48      16.6    2.66    2.92           0.354
bigint64_arith          1.00     11.2     10.0    6.03     9.94    n/a   0.459           0.0892      4.72         2.40      10.7    1.78    1.26           1.27
bigint256_arith         1.00      3.70     3.73   2.29     3.87    n/a   1.85            1.11        2.89         1.93       5.58   1.13    0.697          0.417
Geomean                 1.00     11.4     11.9    2.36     9.68    n/a   1.20            0.726       5.21         1.39      12.3    2.01    1.32           0.227
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS   v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       (interpreter)  (JIT)
empty_loop              ns      3.77      54.1       44.0      4.74      33.7   n/a      1.23            1.42       18.2          2.51     28.7       4.54     6.05          0.611
empty_down_loop         ns      2.61      55.8      197       18.1       36.6   n/a      1.35            1.48       14.2          2.44     21.3       4.29     5.38          0.566
empty_down_loop2        ns      2.61      64.1       86.5      4.80      30.3   n/a      4.49            1.40       26.1          5.30     55.4       6.80     6.88          0.588
empty_do_loop           ns      2.48      54.6       48.4      4.72      27.6   n/a      1.11            1.44       14.3          2.52     21.1       5.48     4.92          0.564
date_now                ns     40.2      127        121       35.4       80.3   n/a     38.8            36.5        81.7         43.1     192        25.8     31.5          26.2
date_parse              µs      2.35       3.57       3.61     2.20        n/a  n/a      2.90            2.90        7.85         1.53      8.43      3.10     3.94          3.76
prop_read               ns     12.2      225        200       21.1      133     n/a     11.9             3.04       63.4         12.8     123        27.5     22.3           1.32
prop_write              ns      9.10     143        150        9.96     108     n/a      7.90            2.04       49.7          9.05     96.7      16.9     17.0           0.550
prop_update             ns     14.2      380        498       31.5      183     n/a      7.21            1.64      118           34.4     267        28.7     41.4           1.64
prop_create             ns    261       2763       2705      598       3253     n/a    502             590        1708          379      2856       596      230            93.5
prop_clone              ns    141       3912       3902      196       1586     n/a    112             123        1453          392      2286       793       27.3          21.0
prop_delete             ns    548       5777       5697     1187       8279     n/a    754            1587        2955         1060      4712      1197      510           411
array_read              ns     28.3      408        414       55.1      240     n/a     22.8             7.56      140           25.7     288        61.9     77.0           4.68
array_write             ns     20.0      233        232       24.8      218     n/a     14.4             7.29      114           21.8     632        32.3     78.2           1.39
array_update            ns     32.8      520        578       80.0      324     n/a     16.1            12.3       170           56.0     600        63.2    129             3.19
array_prop_create       µs      6.98     116        113       22.9       49.4   n/a      8.24            6.26       26.8          8.50     93.3      12.2     13.8           1.93
array_slice             ns    697      37848      37665     2693      12807     n/a   2504            2511       21623         1252     26903     10738      118            90.4
array_length_read       ns     12.0      185        190       18.4      104     n/a     10.7             3.04       80.1         12.0     117        26.8     21.5           3.00
array_length_decr       µs      7.07     138        120       74.1       61.4   n/a      7.39            6.16       60.4         14.5      86.5      22.0     25.5          17.6
array_hole_length_decr  µs     20.4      142        167       73.1      804     n/a     14.9            20.2        97.4         55.2     149        46.9     26.5          19.6
array_push              µs      7.79      93.2      100       13.9       70.9   n/a      7.04            3.23       39.1          7.07     66.3      16.7      7.68          0.960
array_pop               µs      6.53      81.6       76.9     29.3       81.6   n/a      9.53            2.94       72.5         15.0      74.8      20.4      8.67          1.24
typed_array_read        ns     55.7      425        434       79.2      281     n/a     54.3             8.94      159           65.0     291        64.9     85.9           4.73
typed_array_write       ns     24.5      436        422       91.4      495     n/a     26.8             9.42      148           61.9     741        64.5     74.5           1.40
arguments_read          ns    168       4048       3903      212       2162     n/a    168              17.6       860          166          n/a    283      206            24.2
arguments_strict_read   ns    159       3575       3644      224       1883     n/a    174              18.1       570          137          n/a    243      192            32.4
global_read             ns     12.5      210        203       18.5       80.7   n/a     10.1             3.02       46.8          9.05    104        26.9     18.4           0.721
global_write            ns      6.53     246        253       16.0      133     n/a      6.97            6.07       52.5          6.76    142        15.0     15.3           0.811
global_write_strict     ns      6.73     337        291       16.3      129     n/a      7.11            6.07       59.2          7.03    287        15.0     15.8           0.838
local_destruct          ns     77.3      848        984      127       2141     n/a    114              89.6       605          141      3898       189      186             7.26
global_destruct         ns    116       1291       1157      115       2571     n/a    235             178        1197          129      1396       271      199            13.0
global_destruct_strict  ns     95.9     1330       1441      116       2419     n/a    106              98.0       537          122      1438       180      205            12.9
global_func_call        ns     32.3      305        440       75.0      251     n/a     17.6             3.06      180           28.0     220        59.2     72.2           0.458
func_call               ns     23.7      247        251       63.1      246     n/a     15.8            27.8       182           36.9     234        65.8     70.7           0.466
func_closure_call       ns     23.9      257        251       75.7      460     n/a     85.7            26.4       184           31.0     197        63.2     64.3           9.82
int_arith               µs      4.67      84.0       86.2      8.04      36.2   n/a      3.87            1.51       27.2          4.02     45.5       9.75     9.52          0.359
float_arith             µs      7.07     133        136        9.41      44.7   n/a      5.02            1.45       32.2          6.34     59.3      12.5     17.3           0.733
map_set_string          µs    122        445        444      104        550     n/a    121             178         399          142       483       133       58.7          22.5
map_set_int             µs     76.2      290        298       78.9      426     n/a     86.0            66.0       241           70.8    5603        82.5     58.2          14.4
map_set_bigint          µs    115        440        474      150           n/a  n/a    112              73.0       319           85.2    8754        89.1    121            76.2
map_delete              µs    151        458        453      105        676     n/a    141             109         383          166          n/a    134       59.7          25.3
weak_map_set            µs     63.5   207773     199828     2162        200     n/a     97.3            81.2       152           57.4        n/a     48.2     49.7          18.2
weak_map_delete         µs    186       5492       4197      179        624     n/a    261             200         313           89.5        n/a    114       83.1          35.0
array_for               ns    617       7380      24106     1080       4512     n/a    542             192        3065          504      4987      1109     1249           104
array_for_in            µs      1.58      25.5       25.1      3.48       9.92  n/a      0.817           0.763       8.46         2.81     12.4       3.57     1.48          1.22
array_for_of            ns    812       6356       6559     1295       7895     n/a    438             311        4662          876      6629      1636     2539           372
math_min                µs     13.2      111        110       25.6       79.3   n/a     14.2             1.49       73.2         17.3      89.7      16.9     17.8           0.278
regexp_ascii            µs    104        922       1045      172        424     n/a    108             107         257          141      1047       116       43.7          26.7
regexp_utf16            µs    111        981        974      226        420     n/a    129             169         336          198      1503       156       41.8          27.6
regexp_replace          µs    130        910        911      284        480     n/a    158             125         443          251      5053       606       79.3          61.6
string_length           ns     12.8      348        337       18.1      107     n/a      9.32            2.98       82.0          9.98    112        27.6     27.4           2.06
string_build1           µs      6.86      75.7       75.7     40.0      167     n/a     18.1            24.6        48.5          9.74    110        12.3     10.9           2.27
string_build1x          µs      7.14      76.7       76.7     30.5      127     n/a     29.2            14.5        32.6          9.61    110        17.3     12.5           2.30
string_build2c          µs      7.43      78.1       77.6     31.5      202     n/a     14.1            14.6        32.1          9.54    130        14.2     10.8           2.25
string_build2           µs      8.50      79.5       80.1     28.7      126     n/a     28.1            13.5        66.9         22.4     129        39.9     11.1           2.42
string_build3           µs      8.62      88.0       91.7     24.2      130     n/a     27.3            23.9        58.2         26.5     118        27.4     12.6           2.27
string_build4           µs     40.3       81.7       85.9     30.6      136     n/a     29.8            13.9        65.8         34.6     122        39.4     11.0           2.25
string_build_large1     µs    170       1569       1558      558     134715     n/a    292             337        1421          196     26754       707      217           144
string_build_large2     µs    207       1867       1869      463     143677     n/a    550             475        1438          715     27797       714      252           142
string_concat           ns    229       1782       1762     1637       1807     n/a   1729            1816        1023          555      3610       627      208           174
string_array_join       ns    243       1550       1550      555       1382     n/a    864             878         853          325      1805       606      238           223
string_template         ns    118        718        707     1286       1510     n/a    395             567         761          307      2805       360      254           132
int_to_string           ns     37.9      229        230       81.8      215     n/a     86.6            60.6       169           67.2     279        64.7     38.1          10.4
int_toString            ns     50.3      355        356       99.2      278     n/a     78.3            62.8       289           76.3     378        87.0     47.5          15.8
float_to_string         ns    142        476        480      248        246     n/a    226             166         662          151       896       428      126             0.334
float_toString          ns    149        474        508      260        322     n/a    171             143         790          154      1050       419      140            92.3
float_toFixed           ns    200       1588       1982      472        563     n/a    262           11235         601          261       714       193      258           183
float_toPrecision       ns    206        607        613     1580        562     n/a    209             178         559          243       767       247      176           133
float_toExponential     ns    200        574        582     1543        765     n/a    466             188         579          239       777       238      178           128
string_to_int           ns     11.0      127        124       51.0       59.5   n/a     15.4             1.42      124           53.6     174        60.5     14.9           3.77
string_to_float         ns     12.3      129        162       51.0       74.6   n/a     31.5             3.73      164           99.1     187        74.3     33.6          21.2
bigint32_arith          µs      7.78     191        201      123        193     n/a      7.79            1.49      125           42.7     129        20.7     22.8           2.76
bigint64_arith          µs     18.7      210        187      113        186     n/a      8.61            1.67       88.5         45.0     201        33.5     23.7          23.8
bigint256_arith         µs     53.8      199        200      123        208     n/a     99.7            59.7       156          104       300        61.0     37.5          22.4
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
| date | 2026-12-07T22:32:06+09:00 | 2026-12-07T22:36:00+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.5.0-alpha.0.20261207132015-b4301ef428d0 | v0.5.0-alpha.0.20261207132015-b4301ef428d0 |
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
| github.com/tommie/v8go | v0.45.0 | v0.45.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 7.28 7.72 8.01 | 5.50 6.62 7.46 |
| load-end | 5.50 6.62 7.46 | 6.79 7.36 7.55 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
