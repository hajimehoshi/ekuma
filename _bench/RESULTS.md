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
Richards      1.00    5.79   7.20  1.29    6.99     41.2   1.04           0.194        3.79         1.13      5.90  1.77     6.22             1.32           0.0505
DeltaBlue     1.00    6.76   8.46  1.75    8.13     63.9   1.31           0.169        5.50         1.84      7.72  2.42     8.36             1.75           0.0213
Encrypt       1.00   12.2   14.1   1.72    6.86     57.8   1.04           0.222        3.80         1.29       n/a  2.16     6.05             1.87           0.0435
Decrypt       1.00   11.6   14.3   1.93    6.73     58.9   1.04           0.227        3.83         1.30       n/a  2.18     6.02             1.90           0.0412
RayTrace      1.00   11.9   14.0   1.60   10.4      50.2   1.24           0.291        5.63         1.60     11.8   2.47     7.27             1.31           0.0448
Earley        1.00    6.12   7.07  1.17    5.23     43.8   1.03           0.678        3.86         1.53       n/a  2.19     3.83             0.802          0.0519
Boyer         1.00    7.11   9.17  1.16    7.14     52.1   0.868          0.464        3.93         1.04       n/a  1.86     5.02             1.07           0.0715
RegExp        1.00   14.2   14.3   1.39    8.15       n/a  0.911          0.319       12.1          1.68     37.9   9.46     8.34             0.802          0.295
Splay         1.00    4.24   6.33  1.13    4.52     30.8   0.991          0.613        3.00         0.976     5.66  1.56     4.38             0.851          0.238
NavierStokes  1.00   14.8   18.8   1.43    7.37     85.8   1.04           0.256        4.80         1.32     12.6   2.31     8.92             2.47           0.154
Geomean       1.00    8.73  10.7   1.43    6.99     51.8   1.04           0.308        4.63         1.34     10.6   2.42     6.22             1.32           0.0714
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.27     7.33     9.16    1.65     8.85      52.1     1.32           0.246        4.82         1.44      7.50     2.24     7.90            1.68           0.0642
DeltaBlue     ms      1.70    11.3     14.3     2.98    13.7      107       2.17           0.280        9.12         3.13     13.1      4.07    13.8             2.96           0.0360
Encrypt       ms      1.68    20.5     23.9     2.87    11.5       97.9     1.74           0.371        6.38         2.16       n/a     3.64    10.2             3.13           0.0729
Decrypt       ms     31.0    360      448      59.6    208       1865      32.3            6.96       117           40.4        n/a    68.1    188              59.1            1.27
RayTrace      ms      8.33   100      117      13.4     87.0      418      10.3            2.46        47.8         13.3      98.0     20.3     60.4            10.9            0.392
Earley        ms      1.90    11.7     13.4     2.23     9.89      83.9     1.94           1.28         7.31         2.89       n/a     4.19     7.25            1.52           0.0986
Boyer         ms     29.1    208      267      34.5    212       1545      25.8           13.8        114           30.3        n/a    54.2    146              31.2            2.09
RegExp        ms     14.7    209      209      20.4    119           n/a   13.4            4.70       180           24.8     560      140      124              11.8            4.33
Splay         µs    673     2855     4218     751     3102      21263     679            410         2034          657      3824     1057     2918             567            159
NavierStokes  ms     18.7    280      354      26.8    138       1606      19.3            4.77        90.0         25.0     236       43.5    167              46.3            2.91
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     16.7     16.9    1.84     8.43    n/a   0.482          0.580        5.68         0.974      8.56   1.68     10.6            2.46           0.223
empty_down_loop         1.00     18.0     18.4    2.08    11.7     n/a   0.488          0.664        6.43         1.07       9.22   1.88     11.9            2.23           0.243
empty_down_loop2        1.00     21.2     21.3    2.01    11.1     n/a   2.05           0.261        7.38         1.67      15.2    2.50     11.5            2.76           0.247
empty_do_loop           1.00     18.9     18.7    2.00    11.8     n/a   0.457          0.594        5.68         0.993      8.57   2.30      7.05           2.09           0.234
date_now                1.00      2.90     2.96   0.884    2.01    n/a   0.952          0.868        2.07         1.10       3.66   0.559     4.00           0.785          0.619
date_parse              1.00      2.20     2.35   1.53      n/a    n/a   0.987          1.04         5.27         1.06       5.60   1.86      2.25           2.64           2.43
prop_read               1.00     16.1     16.2    1.58    11.1     n/a   0.874          0.281        5.39         1.04      10.4    2.34     10.3            1.82           0.102
prop_write              1.00     12.8     16.2    1.12    11.7     n/a   0.717          0.226        5.50         1.01      11.0    1.95     12.4            1.87           0.0624
prop_update             1.00     18.7     22.4    2.39    14.7     n/a   0.585          0.132        7.37         1.55      17.1    2.22     14.8            3.12           0.129
prop_create             1.00     10.7      9.65   2.23    13.1     n/a   1.87           1.55         5.00         1.43      10.8    2.32      3.42           0.918          0.344
prop_clone              1.00     33.3     33.5    1.73    13.7     n/a   0.929          0.964       13.5          3.68      21.6    7.51     51.5            0.260          0.203
prop_delete             1.00      8.70     8.74   1.86    11.8     n/a   1.08           1.06         3.91         1.50       6.27   1.92     12.3            0.842          0.704
array_read              1.00     14.9     15.1    1.99     8.92    n/a   0.846          0.277        5.33         0.964     11.0    2.36     12.0            2.77           0.173
array_write             1.00     11.5     11.8    1.25    11.2     n/a   0.716          0.367        5.72         1.11      31.9    1.65     13.3            3.22           0.0698
array_update            1.00     17.3     17.9    2.89    11.6     n/a   0.573          0.440        6.13         2.26      21.5    2.43     21.3            4.67           0.116
array_prop_create       1.00     16.4     17.8    3.43     7.06    n/a   1.18           0.693        4.04         1.31      14.0    2.03      8.06           2.10           0.285
array_slice             1.00     64.6     64.4    4.08    18.8     n/a   3.37           3.37        38.4          2.28      53.1   19.0       1.18           0.207          0.156
array_length_read       1.00     15.6     17.5    1.73     9.98    n/a   0.902          0.295        6.81         1.13      11.2    2.59     11.3            2.01           0.263
array_length_decr       1.00     14.0     15.1    8.08     8.22    n/a   0.931          0.640        8.30         2.04      11.7    2.91      9.12           3.49           2.43
array_hole_length_decr  1.00      9.22    10.3    4.68     7.75    n/a   0.543          0.368        6.93         3.58      11.0    3.64      5.27           2.02           1.38
array_push              1.00     11.7     13.4    1.86     9.74    n/a   0.858          0.247        5.46         1.00       9.47   1.83      8.35           1.16           0.141
array_pop               1.00      9.81    10.4    4.14    11.6     n/a   0.777          0.322       10.0          2.11       9.80   2.86      8.88           1.21           0.175
typed_array_read        1.00      8.23     8.35   1.72     5.98    n/a   0.835          0.159        3.20         1.27       6.05   1.29      7.71           1.68           0.120
typed_array_write       1.00      9.32    14.2    3.34    16.8     n/a   0.963          0.336        5.31         1.83      23.1    2.06     13.2            2.51           0.0503
arguments_read          1.00     22.7     22.9    1.43    11.3     n/a   1.12           0.131        5.85         0.851       n/a   2.10      7.04           1.31           0.204
arguments_strict_read   1.00     22.0     21.9    1.38    11.3     n/a   1.15           0.130        3.80         0.878       n/a   1.69      7.21           1.27           0.199
global_read             1.00     15.3     15.3    1.66     7.39    n/a   0.901          0.278        4.19         0.834      9.43   2.58     11.0            1.49           0.0634
global_write            1.00     34.7     34.3    2.43    20.2     n/a   1.08           0.859        7.54         1.01      21.5    2.36     19.9            2.32           0.124
global_write_strict     1.00     42.8     40.9    2.31    18.4     n/a   0.976          0.828        7.49         1.01      21.4    2.08     19.2            2.25           0.118
local_destruct          1.00      6.87     9.66   1.44    24.9     n/a   1.20           0.831        7.39         1.70      49.4    2.46     53.9            2.41           0.0939
global_destruct         1.00      8.47    10.6    1.04    20.0     n/a   0.851          0.768        5.17         1.21      13.2    1.71     39.8            1.94           0.133
global_destruct_strict  1.00     10.8     12.5    1.03    19.4     n/a   0.840          0.775        5.23         1.23      13.2    1.71     39.4            1.95           0.133
global_func_call        1.00     13.4     13.3    3.00    10.6     n/a   0.831          0.136        8.01         1.22      10.1    2.65     11.8            3.07           0.0208
func_call               1.00     10.3      9.89   2.60     9.40    n/a   0.607          0.124        7.16         1.08       7.42   2.38      8.99           2.79           0.0188
func_closure_call       1.00     12.6     11.9    3.19    12.5     n/a   0.712          0.848        7.57         1.33       8.99   2.95     11.0            2.77           0.424
int_arith               1.00     20.5     23.1    2.38    10.3     n/a   1.09           0.426        7.85         1.21      12.3    2.72     12.2            2.71           0.0990
float_arith             1.00     19.4     21.9    1.63     7.43    n/a   0.686          0.245        5.40         1.05      10.1    2.13      9.66           2.77           0.122
map_set_string          1.00      3.85     3.97   0.928    4.78    n/a   0.937          0.602        3.76         1.36       4.70   1.31      4.50           0.542          0.150
map_set_int             1.00      3.37     3.68   0.988    5.98    n/a   0.848          0.654        3.09         0.939     64.3    1.08      4.37           0.767          0.187
map_set_bigint          1.00      3.90     4.24   1.46      n/a    n/a   0.886          0.557        3.25         0.900     88.2    0.843     4.59           1.12           0.749
map_delete              1.00      3.42     3.53   0.801    5.13    n/a   0.890          0.588        3.02         1.25        n/a   1.04      4.11           0.463          0.200
weak_map_set            1.00   2616     2206     37.3      3.08    n/a   1.00           1.25         2.32         0.908       n/a   0.822     3.48           0.667          0.302
weak_map_delete         1.00    242       55.0    1.11     4.74    n/a   1.39           1.20         2.73         0.801       n/a   0.982     4.13           0.728          0.312
array_for               1.00     12.0     13.4    1.66     7.97    n/a   0.826          0.254        5.37         0.891      8.98   2.08     10.2            2.43           0.184
array_for_in            1.00     23.5     23.5    3.50     9.87    n/a   0.830          0.692        7.45         2.48      11.1    3.28      6.70           1.47           1.24
array_for_of            1.00     12.6     17.8    2.44    15.0     n/a   1.06           0.767       11.9          2.38      13.4    3.87    152              6.74           0.731
math_min                1.00      6.93     7.67   1.70     5.48    n/a   0.969          0.103        4.95         1.14       6.07   1.13      8.63           1.23           0.0584
regexp_ascii            1.00      8.02     9.12   1.62     3.54    n/a   0.950          0.586        2.23         1.12       9.18   0.898     3.95           0.371          0.264
regexp_utf16            1.00      7.36     7.69   1.75     3.75    n/a   1.08           0.775        2.47         1.44       9.20   1.11      3.43           0.368          0.232
regexp_replace          1.00      6.47     6.87   2.11     3.57    n/a   1.16           0.761        3.43         1.94      42.8    4.73     14.3            0.638          0.469
string_length           1.00     19.1     26.6    1.45     8.69    n/a   0.707          0.233        6.58         0.802      8.92   2.17      9.48           2.10           0.163
string_build1           1.00     10.2     11.4    4.31    17.1     n/a   0.967          0.823        4.81         1.49      17.1    1.77      7.79           1.81           0.359
string_build1x          1.00     10.4     11.3    4.31    17.0     n/a   0.946          0.826        4.92         1.52      16.9    1.91      7.73           1.76           0.349
string_build2c          1.00      9.73    10.6    4.09    23.5     n/a   0.904          0.916        4.79         1.42      18.8    2.02      7.47           1.62           0.333
string_build2           1.00     10.3     11.5    4.27    16.9     n/a   0.948          0.821       10.1          1.91      21.9    5.93      8.14           1.75           0.364
string_build3           1.00     10.1     13.2    3.25    15.2     n/a   1.67           1.37         8.85         4.15      16.1    3.75      6.96           1.70           0.319
string_build4           1.00      2.68     2.99   1.12     4.48    n/a   0.922          0.195        2.43         1.32       4.54   1.44      2.17           0.432          0.0932
string_build_large1     1.00      8.67     9.60   3.40   694       n/a   0.870          1.01         9.47         1.28     186      4.91      6.67           1.47           0.963
string_build_large2     1.00     10.6     10.3    2.53   596       n/a   1.35           0.959        8.36         4.31     164      4.22      5.77           1.51           0.856
string_concat           1.00      7.71     7.66   7.50     8.32    n/a   1.28           1.23         5.04         2.69      17.7    3.06     19.0            0.971          0.836
string_array_join       1.00      6.88     6.97   2.63     3.52    n/a   0.864          0.708        4.19         1.59       8.84   3.00      2.57           1.19           1.11
string_template         1.00      5.27     5.25   9.13    11.5     n/a   3.10           1.78         5.94         2.41      22.3    2.80      7.68           2.08           1.59
int_to_string           1.00      6.03     6.14   2.19     5.85    n/a   1.51           0.951        4.65         1.86       7.84   1.82      3.38           1.02           0.278
int_toString            1.00      7.57     7.54   2.05     5.81    n/a   1.49           0.747        6.04         1.54       7.98   1.80      7.28           0.958          0.310
float_to_string         1.00      4.26     4.21   2.23     2.27    n/a   0.932          0.974        6.19         1.39       8.33   3.78      3.73           1.18           0.590
float_toString          1.00      4.03     3.99   2.18     2.70    n/a   1.00           0.888        6.79         1.28       8.82   3.67      5.60           1.15           0.792
float_toFixed           1.00      8.41     8.33   2.12     2.40    n/a   1.02           0.846        2.71         1.09       3.88   1.05      3.54           1.30           0.949
float_toPrecision       1.00      3.21     3.22   7.97     3.00    n/a   1.17           0.874        2.90         1.26       4.13   1.22      3.80           1.08           0.695
float_toExponential     1.00      3.20     3.09   8.09     3.12    n/a   1.18           0.919        2.87         1.22       3.90   1.20      3.64           0.935          0.656
string_to_int           1.00      9.09    11.9    5.39     5.82    n/a   1.47           0.146       12.2          5.00      16.6    6.00      6.07           1.42           0.368
string_to_float         1.00     10.1     10.6    4.44     6.36    n/a   1.57           0.302       13.6          8.14      15.6    5.97      6.80           2.51           1.80
bigint32_arith          1.00     24.1     25.0   16.0     24.1     n/a   1.02           0.209        9.81         4.92      14.6    2.66     14.4            2.87           0.537
bigint64_arith          1.00     22.7     22.9   13.9     21.8     n/a   0.954          0.212       11.1          5.81      21.4    3.43     13.9            3.08           2.83
bigint256_arith         1.00      3.23     3.37   2.16     3.39    n/a   1.21           0.984        2.74         1.82       5.20   1.11      3.23           0.664          0.399
Geomean                 1.00     11.5     12.1    2.50     9.64    n/a   0.982          0.525        5.56         1.51      13.1    2.21      8.24           1.48           0.280
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.41      39.2       39.0      4.44      20.5   n/a      1.16           1.37        13.7          2.31     20.6       4.04     25.6             6.13          0.537
empty_down_loop         ns      2.22      38.7       41.4      4.67      24.8   n/a      1.08           1.49        14.3          2.38     20.5       4.09     25.2             4.88          0.532
empty_down_loop2        ns      2.16      45.5       45.9      4.34      23.9   n/a      4.43           0.563       15.9          3.61     32.7       5.38     24.7             5.97          0.534
empty_do_loop           ns      2.30      43.1       43.1      4.51      27.1   n/a      1.05           1.37        13.1          2.29     19.7       5.28     16.2             4.80          0.532
date_now                ns     39.6      116        117       34.9       79.5   n/a     37.9           34.4         80.6         42.6     145        22.1     158              31.3          24.2
date_parse              µs      1.49       3.27       3.50     2.29        n/a  n/a      1.48           1.57         7.63         1.51      8.33      2.81      3.42            3.89          3.64
prop_read               ns     11.3      182        184       17.9      126     n/a      9.93           3.19        61.1         11.8     118        26.4     117              20.7           1.15
prop_write              ns      8.52     110        139        9.58     100     n/a      6.34           1.93        47.5          8.64     95.8      16.6     106              16.1           0.532
prop_update             ns     12.0      224        269       28.8      177     n/a      7.01           1.58        88.4         18.6     205        26.6     178              37.4           1.55
prop_create             ns    252       2532       2399      528       3131     n/a    446            441         1203          360      2729       570       812             222            82.1
prop_clone              ns    102       3425       3412      181       1395     n/a     94.7           98.3       1374          376      2233       765      5540              26.7          20.4
prop_delete             ns    576       5010       4963     1059       6715     n/a    611            600         2230          853      3560      1112      7071             486           404
array_read              ns     25.7      382        387       55.5      230     n/a     22.2            7.11       137           24.7     283        60.7     309              72.6           4.50
array_write             ns     19.1      221        224       24.1      214     n/a     13.7            6.99       109           21.2     606        31.4     254              61.5           1.34
array_update            ns     27.0      469        483       78.3      314     n/a     15.5           11.9        166           61.1     581        65.5     575             126             3.13
array_prop_create       µs      6.36     105        113       21.8       44.9   n/a      7.53           4.41        25.7          8.32     89.1      12.9      51.3            13.4           1.82
array_slice             ns    527      34274      34236     2184       9835     n/a   1774           1808        20286         1208     29581     10042       620             110            83.3
array_length_read       ns     10.1      159        178       17.6      102     n/a     10.0            3.24        70.5         11.4     113        26.2     114              20.4           2.75
array_length_decr       µs      7.09      99.1      106       57.3       58.2   n/a      6.61           4.54        58.9         14.3      82.8      20.7      64.3            24.7          17.1
array_hole_length_decr  µs     12.3      113        127       57.5       95.3   n/a      6.67           4.48        85.1         43.8     135        44.3      64.1            24.8          16.9
array_push              µs      6.71      78.8       90.1     12.4       65.7   n/a      5.79           1.67        36.7          6.75     63.3      12.3      55.8             7.74          0.943
array_pop               µs      6.83      67.4       70.3     27.7       78.3   n/a      5.30           2.19        68.3         14.5      66.3      19.2      60.6             8.13          1.19
typed_array_read        ns     47.8      442        466       85.8      277     n/a     38.6            7.36       153           61.0     280        63.6     356              77.4           5.57
typed_array_write       ns     26.7      250        389       91.4      450     n/a     25.8            8.97       143           50.1     625        55.0     354              67.2           1.34
arguments_read          ns    153       3348       3382      218       1668     n/a    167             19.6        862          128          n/a    310      1047             202            30.6
arguments_strict_read   ns    148       3240       3256      212       1683     n/a    171             19.4        574          132          n/a    252      1105             196            30.8
global_read             ns     11.0      169        170       17.8       79.7   n/a      9.65           2.98        45.0          8.94    101        28.9     118              16.1           0.694
global_write            ns      6.45     231        236       15.7      140     n/a      7.16           5.76        49.3          6.53    149        15.4     128              15.0           0.796
global_write_strict     ns      6.80     284        279       15.7      124     n/a      6.65           5.40        50.8          6.79    138        14.2     127              15.3           0.797
local_destruct          ns     78.9      542        762      112       1984     n/a     93.1           64.3        572          131      3825       190      4175             190             7.42
global_destruct         ns     98.4      921       1075      101       1941     n/a     82.8           75.5        509          119      1295       168      3872             190            14.2
global_destruct_strict  ns     97.9     1035       1223      101       1895     n/a     87.0           77.1        512          121      1296       168      3858             190            13.1
global_func_call        ns     23.0      308        295       69.0      243     n/a     20.3            3.00       177           27.1     224        58.5     267              69.9           0.480
func_call               ns     24.7      249        251       70.1      243     n/a     15.1            3.02       174           26.3     180        60.5     224              69.1           0.459
func_closure_call       ns     22.7      287        270       72.6      286     n/a     17.1           19.3        173           31.6     204        67.1     258              63.4          10.3
int_arith               µs      3.40      69.4       78.0      8.06      35.0   n/a      3.74           1.48        26.6          4.09     41.8       9.27     41.4             9.18          0.335
float_arith             µs      6.02     118        130        9.87      44.2   n/a      4.08           1.46        31.9          6.38     61.0      12.7      58.9            16.7           0.731
map_set_string          µs    104        395        413       95.2      491     n/a     96.1           61.8        386          139       489       136       471              56.2          15.4
map_set_int             µs     71.9      238        259       69.6      430     n/a     60.7           47.3        218           66.1    4529        76.3     308              54.3          13.2
map_set_bigint          µs     97.2      380        406      140           n/a  n/a     87.1           54.2        323           86.9    8656        85.8     453             109            73.7
map_delete              µs    128        438        464      102        662     n/a    116             74.2        386          161          n/a    133       518              59.3          25.7
weak_map_set            µs     59.7   160039     131585     2280        184     n/a     59.7           74.6        138           54.0        n/a     49.4     213              40.8          18.0
weak_map_delete         µs    109      26416       6581      128        510     n/a    151            131          299           87.8        n/a    108       451              79.5          34.1
array_for               ns    528       6270       7251      901       4259     n/a    447            132         2905          459      4662      1090      5539            1295            99.4
array_for_in            µs      1.06      24.9       22.6      3.28       9.31  n/a      0.783          0.711        7.99         2.63     11.8       3.41      6.33            1.43          1.16
array_for_of            ns    367       4620       6362      917       5346     n/a    390            280         4367          868      4870      1410     55156            2472           253
math_min                µs     14.6       96.8      111       25.0       78.8   n/a     14.1            1.51        71.5         16.7      88.2      16.4     121              17.6           0.850
regexp_ascii            µs    129       1137       1177      199        422     n/a     98.9           63.1        263          142      1163       116       415              47.8          30.2
regexp_utf16            µs    119        891        933      208        432     n/a    126             91.0        285          175      1101       130       408              42.9          27.6
regexp_replace          µs    135        873        927      284        481     n/a    154            103          463          256      5768       625      1925              86.5          64.1
string_length           ns     12.8      221        335       18.5      110     n/a      9.01           2.97        83.9         10.2     112        27.5     121              26.3           2.09
string_build1           µs      6.51      66.8       72.1     27.6      112     n/a      6.18           5.14        31.1          9.70    111        11.6      50.7            11.8           2.25
string_build1x          µs      6.45      64.7       72.5     29.0      109     n/a      6.06           5.17        31.2          9.77    109        11.8      48.2            10.9           2.25
string_build2c          µs      6.68      64.6       71.2     27.3      157     n/a      6.05           6.17        32.2          9.55    124        13.5      50.5            10.8           2.24
string_build2           µs      6.26      71.6       72.5     27.4      108     n/a      5.99           5.25        63.0         12.0     137        37.5      50.8            11.0           2.27
string_build3           µs      7.05      73.8       93.1     22.9      113     n/a     12.5           10.3         66.1         29.3     117        27.0      49.1            12.0           2.25
string_build4           µs     26.2       72.7       79.8     29.2      117     n/a     25.0            5.13        64.6         34.3     119        38.7      57.1            11.5           2.43
string_build_large1     µs    148       1278       1421      506     102178     n/a    133            155         1451          194     27703       727       987             217           142
string_build_large2     µs    181       1744       1865      457     107613     n/a    235            163         1436          722     28854       738      1041             262           152
string_concat           ns    196       1515       1541     1455       1629     n/a    251            242          998          528      3451       591      3701             190           164
string_array_join       ns    197       1426       1382      520        689     n/a    170            141          826          314      1747       590       508             234           221
string_template         ns    125        696        653     1135       1436     n/a    387            224          752          305      2841       357       962             272           198
int_to_string           ns     36.1      219        222       79.1      208     n/a     54.0           34.1        171           67.9     283        64.1     122              36.8           9.95
int_toString            ns     48.3      370        364       95.3      283     n/a     69.8           35.9        289           74.0     375        85.8     346              46.2          15.1
float_to_string         ns    107        456        458      242        254     n/a    103            104          666          149       898       407       407             127            91.8
float_toString          ns    115        471        467      257        311     n/a    114            102          782          149      1017       430       659             133            93.2
float_toFixed           ns    187       1573       1558      398        445     n/a    191            160          497          198       708       194       653             243           178
float_toPrecision       ns    182        580        581     1447        541     n/a    214            159          531          230       746       222       695             197           126
float_toExponential     ns    188        634        561     1465        567     n/a    218            173          549          231       745       226       683             172           124
string_to_int           ns      9.60      87.3      112       54.3       58.1   n/a     14.7            1.46       120           48.9     160        58.5      58.3            13.7           3.54
string_to_float         ns     11.5      119        124       52.8       73.7   n/a     18.2            3.65       159           94.7     180        71.1      79.8            29.3          21.1
bigint32_arith          µs      6.93     167        173      111        190     n/a      7.40           1.49        71.7         34.7     104        18.6     101              19.9           3.58
bigint64_arith          µs      7.72     175        176      108        164     n/a      7.05           1.64        85.9         44.8     166        26.5     109              23.6          20.7
bigint256_arith         µs     56.5      182        190      122        189     n/a     68.0           53.9        151           98.3     297        59.9     178              37.5          22.8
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
| date | 2026-12-23T17:50:28+09:00 | 2026-12-23T18:02:19+09:00 |
| os | macOS 27.3.1 | macOS 27.3.1 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.7.0-alpha.0.20261223083901-36b14d43f436 | v0.7.0-alpha.0.20261223083901-36b14d43f436 |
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
| load-start | 2.70 4.24 6.27 | 3.99 3.68 4.69 |
| load-end | 3.99 3.68 4.69 | 7.09 5.45 4.81 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
