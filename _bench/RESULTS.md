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
                                                 modernc.org/                  QuickJS  v8go
Benchmark     Ekuma  goja   Sobek  moejs  otto   quickjs       BeastJS  QJS    (C)      --jitless  v8go
Richards      1.00    5.88   5.86  1.06   38.3    4.99         0.942     4.80  1.46     1.07       0.0400
DeltaBlue     1.00    5.56   5.47  1.17   49.9    5.50         1.18      5.09  1.57     1.15       0.0142
Encrypt       1.00    9.60   9.23  1.10   42.5    5.27         0.842      n/a  1.39     1.20       0.0283
Decrypt       1.00   11.1   11.2   1.36   49.0    6.23         1.00       n/a  1.67     1.47       0.0319
RayTrace      1.00   10.5   11.0   1.14   35.7    6.41         1.11      8.04  1.69     0.928      0.0309
Earley        1.00    8.01   8.09  1.16   43.9    6.50         1.45       n/a  1.80     0.726      0.0457
Boyer         1.00    8.91   9.07  1.12   52.6    6.93         0.892      n/a  1.60     0.862      0.0586
RegExp        1.00   12.0   12.1   1.20     n/a  12.5          1.33     30.8   7.70     0.632      0.235
Splay         1.00    5.64   5.28  0.885  27.1    3.56         0.719     4.14  1.16     0.658      0.116
NavierStokes  1.00   15.3   14.4   1.07   68.3    4.85         0.971     9.37  1.71     1.92       0.117
Geomean       1.00    8.78   8.69  1.12   43.9    5.95         1.02      7.85  1.82     1.00       0.0516
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                modernc.org/                    QuickJS  v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   otto      quickjs       BeastJS  QJS      (C)      --jitless  v8go
Richards      ms      1.58     9.30     9.27    1.67     60.6      7.90         1.49      7.60     2.31    1.70       0.0632
DeltaBlue     ms      2.67    14.8     14.6     3.13    133       14.7          3.14     13.6      4.18    3.07       0.0378
Encrypt       ms      2.68    25.7     24.7     2.93    114       14.1          2.25       n/a     3.72    3.23       0.0757
Decrypt       ms     41.1    458      458      56.0    2015      256           41.3        n/a    68.6    60.3        1.31
RayTrace      ms     12.3    129      135      14.0     438       78.7         13.6      98.8     20.8    11.4        0.380
Earley        ms      2.12    17.0     17.2     2.47     93.2     13.8          3.07       n/a     3.82    1.54       0.0969
Boyer         ms     35.3    314      320      39.6    1853      244           31.5        n/a    56.6    30.4        2.07
RegExp        ms     18.5    222      225      22.1        n/a   231           24.6     570      143      11.7        4.35
Splay         µs    956     5386     5050     846     25896     3401          687      3954     1105     629        111
NavierStokes  ms     25.4    388      365      27.2    1733      123           24.6     237       43.4    48.8        2.96
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                               modernc.org/                   QuickJS  v8go
Benchmark               Ekuma  goja     Sobek    moejs   otto  quickjs       BeastJS  QJS     (C)      --jitless  v8go
empty_loop              1.00     16.7     17.0    1.91   n/a    5.82          1.03      8.55   1.70    2.35       0.224
empty_down_loop         1.00     11.8     11.9    1.38   n/a    4.22          0.749     6.12   1.26    1.69       0.164
empty_down_loop2        1.00     18.8     18.6    1.72   n/a    7.62          1.43     13.2    2.18    2.50       0.214
empty_do_loop           1.00     13.6     13.2    1.34   n/a    5.04          0.693     5.99   1.63    1.55       0.165
date_now                1.00      3.23     3.26   0.962  n/a    2.46          1.09      3.88   0.630   0.798      0.659
date_parse              1.00      2.43     2.50   1.61   n/a    7.94          1.02      5.83   2.05    2.77       2.70
prop_read               1.00     14.4     14.5    1.38   n/a    6.89          0.946     9.19   2.13    1.63       0.0859
prop_write              1.00     16.4     16.3    1.10   n/a    6.88          1.03     10.9    1.92    1.92       0.0609
prop_update             1.00     18.7     18.9    2.00   n/a    7.09          1.28     14.4    1.88    2.82       0.121
prop_create             1.00     10.4      8.81   2.00   n/a    5.82          1.25      9.89   2.03    0.889      0.334
prop_clone              1.00     26.8     26.7    1.41   n/a   19.7           2.71     16.4    5.50    0.197      0.149
prop_delete             1.00     16.2     12.9    2.74   n/a   10.5           2.13      9.23   2.98    1.32       1.13
array_read              1.00     14.5     14.9    1.94   n/a    6.96          0.917    10.5    2.22    2.71       0.162
array_write             1.00     11.3     11.5    1.23   n/a    7.09          1.10     30.7    1.60    3.04       0.0662
array_update            1.00     16.2     18.1    2.56   n/a    6.65          1.83     19.2    2.04    4.10       0.110
array_prop_create       1.00     16.2     17.0    3.21   n/a    3.85          1.24     12.8    1.68    1.97       0.273
array_slice             1.00     55.2     51.9    3.66   n/a   78.2           2.07     36.8   14.2     0.176      0.156
array_length_read       1.00     15.4     15.5    1.53   n/a    6.96          0.987     9.79   2.21    1.82       0.240
array_length_decr       1.00     16.8     16.9    8.46   n/a   16.8           1.90     12.4    3.08    3.91       2.56
array_hole_length_decr  1.00      7.88     7.92   3.63   n/a    9.49          2.46      8.45   2.72    1.59       1.23
array_push              1.00      9.90     9.92   1.44   n/a    5.37          0.785     7.43   1.29    0.863      0.104
array_pop               1.00     11.8     12.5    4.40   n/a   19.3           2.10     12.9    3.17    1.32       0.183
typed_array_read        1.00      7.21     7.67   1.38   n/a    6.14          1.06      5.01   1.06    1.59       0.0759
typed_array_write       1.00     19.1     17.2    3.90   n/a    8.63          2.13     26.5    2.36    2.87       0.0558
arguments_read          1.00     28.5     28.8    1.55   n/a   10.9           0.930      n/a   2.05    1.50       0.188
arguments_strict_read   1.00     27.1     26.7    1.53   n/a    8.35          0.951      n/a   1.78    1.65       0.241
global_read             1.00     14.8     13.3    1.44   n/a    4.77          0.751     8.56   2.17    1.37       0.0561
global_write            1.00     30.7     30.6    2.24   n/a    9.11          0.881    18.8    1.92    2.05       0.107
global_write_strict     1.00     37.5     39.6    2.15   n/a    9.00          0.846    18.2    1.85    1.96       0.104
local_destruct          1.00      9.59     9.62   1.35   n/a   13.6           1.52     45.0    2.23    2.14       0.0841
global_destruct         1.00     11.0     11.6    1.07   n/a   10.5           1.13     12.6    1.67    1.98       0.125
global_destruct_strict  1.00     13.2     12.7    1.06   n/a   10.7           1.15     12.6    1.63    1.86       0.124
global_func_call        1.00     10.1     10.4    2.31   n/a    9.56          0.919     7.80   2.00    2.20       0.0153
func_call               1.00     10.2     10.3    2.67   n/a   11.7           1.10      7.61   2.46    2.86       0.0191
func_closure_call       1.00     10.8     11.3    3.28   n/a   12.4           1.45      8.57   2.77    2.87       0.454
int_arith               1.00     14.8     14.5    1.44   n/a    5.40          0.705     7.52   1.77    1.79       0.0637
float_arith             1.00     16.2     16.2    1.16   n/a    4.31          0.741     7.18   1.51    2.13       0.0888
map_set_string          1.00      4.16     4.15   0.984  n/a    5.19          1.44      4.73   1.34    0.588      0.221
map_set_int             1.00      3.75     3.81   1.05   n/a    4.18          0.921    81.2    1.18    0.795      0.194
map_set_bigint          1.00      4.42     4.44   1.58   n/a    5.02          0.898    93.6    0.949   1.24       0.786
map_delete              1.00      3.74     3.49   0.835  n/a    3.95          1.19       n/a   1.00    0.469      0.204
weak_map_set            1.00   2872     2044     33.4    n/a    3.57          0.857      n/a   0.703   0.656      0.302
weak_map_delete         1.00     25.1     20.2    1.21   n/a    3.96          0.755      n/a   0.933   0.706      0.299
array_for               1.00     14.0     14.0    1.63   n/a    6.15          0.871     9.34   2.16    2.43       0.195
array_for_in            1.00     19.1     16.6    2.29   n/a   11.1           1.74      7.62   2.20    0.950      0.759
array_for_of            1.00      6.80     6.72   0.927  n/a   10.8           0.900     5.10   1.48    2.53       0.325
math_min                1.00      7.34     9.39   1.90   n/a    6.64          1.26      5.73   1.10    1.13       0.0184
regexp_ascii            1.00      9.81     9.76   1.82   n/a    3.87          1.47     10.6    1.20    0.485      0.306
regexp_utf16            1.00      9.49     9.76   2.17   n/a    3.67          1.63     10.8    1.29    0.453      0.303
regexp_replace          1.00      7.49     6.99   2.19   n/a    5.17          1.98     39.6    4.69    0.640      0.499
string_length           1.00     31.2     33.7    1.62   n/a   17.5           0.664     7.84   1.78    1.84       0.142
string_build1           1.00      9.43     9.57   3.43   n/a    4.25          1.13     19.3    1.94    2.03       0.347
string_build1x          1.00     10.1     10.1    3.98   n/a    4.98          1.30     14.7    1.65    1.43       0.303
string_build2c          1.00      9.72     9.90   4.61   n/a    5.10          1.72     38.0    1.99    1.37       0.303
string_build2           1.00     10.2     10.1    3.90   n/a   12.6           1.51     15.9    5.04    1.48       0.302
string_build3           1.00     12.6     12.4    3.46   n/a   13.2           3.46     15.7    3.51    1.51       0.291
string_build4           1.00      3.03     2.98   1.32   n/a    4.05          1.30      4.55   1.46    0.409      0.0839
string_build_large1     1.00     12.4     10.8    3.83   n/a   15.5           1.34    189      5.04    1.56       1.01
string_build_large2     1.00     11.4     11.2    3.00   n/a   13.9           4.11    202      4.52    1.53       0.836
string_concat           1.00      7.26     6.79   7.43   n/a   10.4           2.27     15.3    2.66    0.829      0.733
string_array_join       1.00      6.57     6.15   2.25   n/a   10.7           1.28      7.54   2.52    1.03       0.949
string_template         1.00      4.03     4.02   7.56   n/a    8.70          1.84     16.7    2.16    1.51       1.21
int_to_string           1.00      6.23     5.95   2.29   n/a    7.44          1.67      7.77   1.78    1.04       0.297
int_toString            1.00      7.28     7.34   2.11   n/a   10.0           1.52      7.82   1.79    0.986      0.339
float_to_string         1.00      3.01     2.91   1.88   n/a    5.85          0.773     5.40   3.09    0.680      0.606
float_toString          1.00      3.09     3.09   2.12   n/a    7.97          1.02      6.75   2.75    1.11       1.94
float_toFixed           1.00      6.87     6.93   1.91   n/a    4.41          0.845     3.00   0.831   1.03       0.752
float_toPrecision       1.00      2.91     2.86   7.83   n/a    3.79          1.12      3.85   1.11    0.885      0.621
float_toExponential     1.00      2.88     3.05   8.85   n/a    4.16          1.25      4.04   1.23    0.900      0.622
string_to_int           1.00     18.1     18.8    6.84   n/a   21.0           6.53     21.7    8.01    1.94       0.510
string_to_float         1.00     11.9     14.7    5.01   n/a   20.9          10.2      19.1    6.74    2.94       2.48
bigint32_arith          1.00     19.1     19.1   11.9    n/a    8.96          3.47     10.5    1.92    2.12       0.389
bigint64_arith          1.00      7.25     7.49   5.00   n/a    5.36          1.81      6.62   1.07    0.917      0.374
bigint256_arith         1.00      3.69     5.22   2.38   n/a    4.04          1.90      6.33   1.42    0.678      0.450
Geomean                 1.00     11.2     11.1    2.34   n/a    7.55          1.34     11.9    1.99    1.35       0.255
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                           modernc.org/                     QuickJS   v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    otto  quickjs       BeastJS  QJS       (C)       --jitless  v8go
empty_loop              ns      2.39      40.0       40.7      4.56  n/a      13.9          2.46     20.4       4.07     5.62      0.535
empty_down_loop         ns      3.27      38.7       38.8      4.50  n/a      13.8          2.44     20.0       4.11     5.53      0.536
empty_down_loop2        ns      2.51      47.2       46.8      4.32  n/a      19.1          3.59     33.3       5.48     6.28      0.537
empty_do_loop           ns      3.32      45.2       43.7      4.44  n/a      16.8          2.31     19.9       5.41     5.16      0.548
date_now                ns     37.3      120        121       35.8   n/a      91.6         40.8     144        23.5     29.7      24.6
date_parse              µs      1.45       3.52       3.62     2.34  n/a      11.5          1.48      8.45      2.98     4.01      3.92
prop_read               ns     13.1      188        190       18.1   n/a      90.0         12.3     120        27.8     21.3       1.12
prop_write              ns      8.74     143        143        9.58  n/a      60.2          8.98     95.2      16.8     16.8       0.533
prop_update             ns     14.6      274        277       29.2   n/a     104           18.7     210        27.5     41.2       1.76
prop_create             ns    287       2999       2529      575     n/a    1671          358      2838       584      255        95.8
prop_clone              ns    140       3745       3719      196     n/a    2749          378      2282       768       27.4      20.7
prop_delete             ns    412       6688       5329     1127     n/a    4321          876      3800      1226      543       465
array_read              ns     28.9      418        431       56.2   n/a     201           26.5     303        64.2     78.3       4.69
array_write             ns     20.4      230        235       25.1   n/a     144           22.5     624        32.5     62.0       1.35
array_update            ns     30.9      500        558       79.0   n/a     206           56.4     593        63.1    126         3.39
array_prop_create       µs      6.99     113        119       22.4   n/a      26.9          8.69     89.6      11.8     13.8       1.91
array_slice             ns    723      39918      37502     2646     n/a   56505         1493     26634     10270      128       113
array_length_read       ns     11.9      183        184       18.2   n/a      82.5         11.7     116        26.2     21.6       2.84
array_length_decr       µs      6.85     115        116       57.9   n/a     115           13.0      85.1      21.1     26.8      17.5
array_hole_length_decr  µs     16.7      131        132       60.5   n/a     158           41.0     141        45.3     26.4      20.5
array_push              µs      8.80      87.2       87.3     12.7   n/a      47.3          6.91     65.4      11.4      7.60      0.918
array_pop               µs      6.91      81.9       86.4     30.4   n/a     134           14.5      89.2      21.9      9.13      1.26
typed_array_read        ns     62.0      447        475       85.4   n/a     381           65.6     311        65.6     98.3       4.71
typed_array_write       ns     24.3      464        420       95.0   n/a     210           51.7     646        57.5     69.8       1.36
arguments_read          ns    135       3850       3890      210     n/a    1472          126          n/a    278      203        25.4
arguments_strict_read   ns    134       3638       3587      206     n/a    1122          128          n/a    240      222        32.4
global_read             ns     12.3      182        163       17.7   n/a      58.5          9.21    105        26.6     16.7       0.688
global_write            ns      7.54     231        231       16.9   n/a      68.7          6.65    142        14.5     15.5       0.806
global_write_strict     ns      7.83     293        310       16.8   n/a      70.4          6.63    142        14.5     15.4       0.813
local_destruct          ns     87.3      837        839      117     n/a    1184          132      3927       195      187         7.34
global_destruct         ns    103       1125       1189      110     n/a    1082          116      1292       171      204        12.9
global_destruct_strict  ns    102       1351       1299      109     n/a    1096          118      1291       167      191        12.7
global_func_call        ns     29.4      296        307       67.9   n/a     281           27.1     230        58.8     64.7       0.449
func_call               ns     23.7      242        244       63.3   n/a     277           26.0     180        58.3     67.8       0.453
func_closure_call       ns     22.2      240        250       72.8   n/a     275           32.2     190        61.4     63.6      10.1
int_arith               µs      5.46      80.8       79.0      7.86  n/a      29.5          3.85     41.1       9.65     9.78      0.348
float_arith             µs      8.07     131        131        9.37  n/a      34.8          5.98     58.0      12.2     17.2       0.717
map_set_string          µs     98.1      408        407       96.6   n/a     509          141       464       132       57.7      21.7
map_set_int             µs     70.7      265        270       74.1   n/a     296           65.1    5743        83.4     56.3      13.7
map_set_bigint          µs     93.2      412        414      147     n/a     468           83.7    8728        88.4    116        73.3
map_delete              µs    129        483        451      108     n/a     510          153          n/a    129       60.6      26.4
weak_map_set            µs     64.8   186179     132514     2165     n/a     232           55.5        n/a     45.6     42.5      19.6
weak_map_delete         µs    123       3089       2493      149     n/a     488           93.0        n/a    115       87.1      36.9
array_for               ns    539       7559       7539      879     n/a    3316          470      5033      1166     1308       105
array_for_in            µs      1.67      31.7       27.6      3.82  n/a      18.5          2.89     12.7       3.67     1.58      1.26
array_for_of            ns    948       6441       6369      879     n/a   10209          853      4831      1400     2397       308
math_min                µs     15.2      112        143       28.9   n/a     101           19.2      87.3      16.7     17.2       0.281
regexp_ascii            µs     98.8      970        964      180     n/a     383          145      1046       118       47.9      30.2
regexp_utf16            µs    104        988       1016      226     n/a     382          169      1121       134       47.2      31.5
regexp_replace          µs    130        971        905      283     n/a     669          257      5135       607       82.9      64.7
string_length           ns     15.2      474        511       24.5   n/a     266           10.1     119        27.1     27.9       2.16
string_build1           µs      8.58      80.9       82.1     29.4   n/a      36.4          9.69    166        16.6     17.4       2.98
string_build1x          µs      7.33      74.0       74.1     29.2   n/a      36.5          9.53    108        12.1     10.5       2.22
string_build2c          µs      7.63      74.2       75.5     35.2   n/a      38.9         13.1     290        15.2     10.5       2.31
string_build2           µs      7.70      78.7       77.6     30.1   n/a      97.1         11.7     123        38.9     11.4       2.33
string_build3           µs      7.75      97.9       95.9     26.8   n/a     102           26.8     122        27.2     11.7       2.26
string_build4           µs     26.4       80.0       78.7     34.9   n/a     107           34.4     120        38.5     10.8       2.22
string_build_large1     µs    146       1811       1575      560     n/a    2264          196     27610       737      228       148
string_build_large2     µs    177       2018       1988      531     n/a    2456          728     35773       800      271       148
string_concat           ns    242       1759       1645     1800     n/a    2524          550      3710       644      201       178
string_array_join       ns    245       1610       1507      552     n/a    2618          313      1848       618      252       233
string_template         ns    170        685        684     1285     n/a    1479          313      2841       367      257       205
int_to_string           ns     36.4      227        217       83.5   n/a     271           60.7     283        64.9     37.9      10.8
int_toString            ns     48.5      353        356      102     n/a     487           74.0     379        86.8     47.9      16.4
float_to_string         ns    190        573        555      357     n/a    1114          147      1028       589      130       115
float_toString          ns    159        492        492      336     n/a    1267          162      1074       436      177       309
float_toFixed           ns    243       1669       1683      464     n/a    1070          205       728       202      249       183
float_toPrecision       ns    210        612        601     1647     n/a     797          236       810       233      186       131
float_toExponential     ns    194        558        592     1716     n/a     806          242       783       238      174       120
string_to_int           ns      7.29     132        137       49.8   n/a     153           47.6     158        58.4     14.2       3.72
string_to_float         ns     10.6      126        156       53.1   n/a     222          108       202        71.4     31.2      26.2
bigint32_arith          µs      9.61     183        183      114     n/a      86.1         33.3     100        18.4     20.4       3.74
bigint64_arith          µs     24.6      178        184      123     n/a     132           44.6     163        26.2     22.6       9.21
bigint256_arith         µs     55.2      203        288      131     n/a     223          105       349        78.1     37.4      24.8
```

<!-- END jsbench Micro.time -->

## Missing results

<!-- BEGIN jsbench missing -->

- otto in V8 benchmark suite v7 (RegExp): `regexp.js: Line 1096:7 Invalid regular expression: re2: Invalid (?=) <lookahead> (and 1 more errors)`
- QJS in V8 benchmark suite v7 (Encrypt, Decrypt): `ReferenceError: setupEngine is not defined`
- QJS in V8 benchmark suite v7 (Earley, Boyer): `SyntaxError: Octal escape sequences are not allowed in strict mode`
- otto in QuickJS microbench (all 74): `microbench.js: Line 91:18 Unexpected token ) (and 917 more errors)`
- QJS in QuickJS microbench (arguments_read, arguments_strict_read): `ReferenceError: sum is not defined`
- QJS in QuickJS microbench (map_delete, weak_map_set, weak_map_delete): `ReferenceError: len is not defined`

<!-- END jsbench missing -->

## Environment

<!-- BEGIN jsbench environment -->

|  | V8 benchmark suite v7 | QuickJS microbench |
| --- | --- | --- |
| date | 2026-11-29T16:14:11+09:00 | 2026-11-29T16:17:12+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.3.0-alpha.0.20261129071104-fed839d221df | v0.3.0-alpha.0.20261129071104-fed839d221df |
| github.com/dop251/goja | v0.0.0-20261127213540-516d13cfa287 | v0.0.0-20261127213540-516d13cfa287 |
| github.com/grafana/sobek | v0.0.0-20261125131616-0e687e3d4abf | v0.0.0-20261125131616-0e687e3d4abf |
| github.com/MoeForge/moejs | v0.1.1 | v0.1.1 |
| github.com/robertkrimen/otto | v0.5.1 | v0.5.1 |
| modernc.org/quickjs | v0.27.0 | v0.27.0 |
| github.com/liustack/beastjs | v0.33.6 | v0.33.6 |
| github.com/fastschema/qjs | v0.0.6 | v0.0.6 |
| github.com/bellard/quickjs | v0.0.0-20260604125329-3d5e064e9dd6 | v0.0.0-20260604125329-3d5e064e9dd6 |
| github.com/tommie/v8go | v0.44.0 | v0.44.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 7.51 8.15 7.68 | 4.73 6.51 7.07 |
| load-end | 4.73 6.51 7.07 | 7.80 6.50 6.82 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
