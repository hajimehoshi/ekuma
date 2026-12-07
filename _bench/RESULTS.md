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
Richards      1.00    7.54   7.67  1.34    7.77     47.2   1.20           0.229       4.16          1.31      6.55  1.90     1.59           0.0576
DeltaBlue     1.00   10.2   11.5   1.51    8.04     61.9   1.22           0.185       5.72          1.71      6.84  2.08     1.51           0.0303
Encrypt       1.00   13.9   22.8   1.59    5.38     55.4   0.900          0.186       3.08          1.13       n/a  2.01     1.60           0.0416
Decrypt       1.00   14.0   14.2   1.66    7.72     84.2   1.01           0.225       3.61          1.27       n/a  2.13     1.96           0.0389
RayTrace      1.00   15.1   15.9   1.79   11.7      60.5   1.15           0.400       5.46          1.68     11.7   2.39     1.29           0.0421
Earley        1.00    8.04   8.09  1.23    5.44     44.0   1.23           0.713       3.58          1.46       n/a  1.96     0.760          0.0476
Boyer         1.00    8.23   8.01  0.982   7.47     73.1   0.786          0.365       2.95          0.775      n/a  1.43     0.857          0.0556
RegExp        1.00   10.4   12.5   1.13    5.87       n/a  0.664          0.563       8.65          1.23     27.1   6.72     0.604          0.246
Splay         1.00    6.68   6.64  1.09    4.39     36.9   1.12           0.988       2.82          0.885     5.20  1.48     0.837          0.146
NavierStokes  1.00   18.8   18.7   1.35    7.14     81.7   1.00           0.244       4.66          1.34     12.7   2.27     2.45           0.154
Geomean       1.00   10.7   11.6   1.34    6.85     58.5   1.01           0.347       4.21          1.25      9.90  2.19     1.23           0.0667
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                          go-quickjs     go-quickjs  modernc.org/                    QuickJS  v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek    moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      (interpreter)  (JIT)
Richards      ms      1.23     9.30     9.47    1.65     9.59      58.3     1.49           0.283        5.14         1.62      8.09     2.35    1.97           0.0712
DeltaBlue     ms      2.04    20.9     23.4     3.08    16.4      126       2.49           0.379       11.7          3.50     14.0      4.24    3.08           0.0619
Encrypt       ms      2.14    29.8     48.8     3.41    11.5      118       1.92           0.397        6.58         2.42       n/a     4.30    3.42           0.0889
Decrypt       ms     34.4    482      489      57.1    266       2901      34.6            7.76       124           43.9        n/a    73.2    67.6            1.34
RayTrace      ms      8.69   131      139      15.5    102        526       9.99           3.48        47.5         14.6     102       20.8    11.2            0.366
Earley        ms      2.04    16.4     16.5     2.51    11.1       90.0     2.52           1.46         7.31         2.99       n/a     4.01    1.55           0.0972
Boyer         ms     38.5    317      309      37.8    288       2819      30.3           14.1        114           29.9        n/a    55.2    33.0            2.14
RegExp        ms     21.7    226      271      24.4    127           n/a   14.4           12.2        188           26.7     587      146      13.1            5.34
Splay         µs    792     5288     5257     862     3475      29197     884            782         2234          700      4119     1169     663            115
NavierStokes  ms     19.8    373      371      26.8    142       1621      19.9            4.84        92.6         26.7     253       45.0    48.6            3.06
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS  v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      (interpreter)  (JIT)
empty_loop              1.00     16.9     17.0    1.87     8.84    n/a   0.535          0.658        6.60         3.93       8.92   1.73    2.64           0.242
empty_down_loop         1.00     16.2     16.8    1.81     9.72    n/a   0.596          0.570        5.57         0.944      8.22   1.68    2.02           0.225
empty_down_loop2        1.00     19.1     20.7    1.88    10.6     n/a   1.81           0.565        8.67         2.00      24.0    2.51    2.69           0.228
empty_do_loop           1.00     14.0     14.1    1.40     8.20    n/a   0.324          0.493        4.26         0.716      6.18   1.66    1.53           0.168
date_now                1.00      3.32     5.49   1.60     2.13    n/a   1.03           0.991        2.09         1.05       4.04   0.619   0.849          0.677
date_parse              1.00      2.43     2.05   1.34      n/a    n/a   1.69           1.66         4.33         0.843      4.89   1.62    2.80           2.28
prop_read               1.00     16.4     17.4    1.61    11.7     n/a   0.892          0.275        5.97         1.06      10.5    2.34    1.88           0.0947
prop_write              1.00     15.3     15.4    1.02    11.0     n/a   1.44           0.200        4.76         0.915     10.3    1.79    1.99           0.103
prop_update             1.00     21.0     19.8    2.04    13.2     n/a   0.515          0.128        9.32         1.59      15.4    1.97    2.81           0.111
prop_create             1.00      9.38     9.39   2.05    12.6     n/a   1.87           2.38         5.95         1.43      10.7    2.14    0.874          0.334
prop_clone              1.00     30.4     27.8    1.45    11.5     n/a   0.733          0.910        9.59         2.78      18.3    5.56    0.185          0.143
prop_delete             1.00     10.2     10.5    2.01    14.6     n/a   1.34           1.86         4.69         2.28       7.45   1.96    0.924          0.861
array_read              1.00     14.5     15.3    1.97     9.31    n/a   0.855          0.292        5.14         0.932     10.6    2.25    3.03           0.181
array_write             1.00     11.9     11.8    1.27    11.1     n/a   0.738          0.372        5.71         1.11      32.1    1.69    3.24           0.0817
array_update            1.00     16.5     19.4    2.71    10.1     n/a   0.517          0.399        5.62         1.93      20.1    2.02    4.51           0.136
array_prop_create       1.00     18.6     18.7    3.45     7.11    n/a   1.42           1.10         4.14         1.25      13.9    1.74    2.42           0.354
array_slice             1.00     52.6     56.5    4.10    18.5     n/a   3.95           3.76        30.9          1.85      38.5   14.7     0.176          0.144
array_length_read       1.00     15.9     15.8    1.44     8.19    n/a   0.829          0.239        5.50         0.964      9.95   2.37    1.75           0.258
array_length_decr       1.00     15.7     15.4    7.69     8.19    n/a   1.00           0.772        7.97         1.92      11.1    2.89    3.54           2.40
array_hole_length_decr  1.00      8.12     8.45   4.06     6.12    n/a   0.416          0.337        5.24         2.81       8.85   2.75    1.55           1.01
array_push              1.00     12.2     11.8    1.70     9.09    n/a   1.19           0.745        5.57         0.951      8.79   1.55    0.970          0.121
array_pop               1.00     12.8     12.6    4.57    13.8     n/a   1.69           0.462       11.7          2.38      11.0    3.32    1.40           0.194
typed_array_read        1.00      7.58     7.71   1.42     5.12    n/a   0.702          0.137        2.99         1.24       5.48   1.63    1.58           0.103
typed_array_write       1.00     15.1     14.6    3.31    16.2     n/a   0.946          0.336        5.17         1.82      22.9    2.03    2.78           0.0624
arguments_read          1.00     23.9     24.4    1.42    12.5     n/a   1.14           0.115        5.56         1.04        n/a   1.81    1.32           0.155
arguments_strict_read   1.00     23.0     23.6    1.37    12.1     n/a   1.06           0.109        4.35         0.812       n/a   1.59    1.28           0.167
global_read             1.00     14.4     14.6    1.52     7.07    n/a   0.835          0.255        3.91         0.762      8.75   2.24    1.52           0.0656
global_write            1.00     32.0     33.8    2.05    18.8     n/a   0.876          0.771        6.41         0.843     17.7    1.85    1.95           0.103
global_write_strict     1.00     41.4     39.1    2.06    16.7     n/a   0.917          0.801        6.70         0.889     18.2    1.88    2.03           0.106
local_destruct          1.00     10.2     10.3    1.59    25.5     n/a   1.52           1.27         7.30         1.66      47.0    2.38    2.42           0.0886
global_destruct         1.00     11.6     12.8    1.39    23.2     n/a   1.13           0.981        8.26         1.26      13.5    1.72    1.97           0.130
global_destruct_strict  1.00     14.8     12.9    1.09    23.4     n/a   1.03           0.990        5.20         1.23      12.9    1.71    1.93           0.129
global_func_call        1.00      9.76     9.65   2.12     7.59    n/a   0.589          0.0975       7.49         1.13       7.25   1.86    2.27           0.0142
func_call               1.00     10.6     10.6    2.71     9.77    n/a   0.638          0.970        7.35         1.12       7.73   2.48    2.85           0.0195
func_closure_call       1.00     11.3     11.5    3.33    12.8     n/a   3.98           1.20         8.33         1.37       9.26   2.98    2.95           0.432
int_arith               1.00     17.5     16.7    1.66     7.49    n/a   0.777          0.296        5.53         0.846      8.71   1.97    1.93           0.0738
float_arith             1.00     19.7     19.7    1.33     6.37    n/a   0.702          0.209        4.48         0.869      8.39   1.72    2.48           0.103
map_set_string          1.00      3.79     3.82   0.885    4.83    n/a   1.09           1.14         3.46         1.26       4.26   1.21    0.504          0.141
map_set_int             1.00      3.53     3.53   0.946    5.30    n/a   1.08           0.810        2.83         0.864     60.6    1.05    0.720          0.174
map_set_bigint          1.00      3.42     3.39   1.15      n/a    n/a   1.63           0.676        2.34         0.616     65.3    0.645   0.855          0.568
map_delete              1.00      3.16     3.12   0.731    4.72    n/a   0.935          0.755        2.69         1.10        n/a   0.904   0.415          0.175
weak_map_set            1.00   2585     3583     33.9      2.85    n/a   0.952          1.60         2.18         0.881       n/a   0.705   0.612          0.290
weak_map_delete         1.00     41.9     36.0    1.16     4.71    n/a   1.75           1.56         2.52         0.725       n/a   0.887   0.658          0.295
array_for               1.00     13.3     13.1    1.52     7.48    n/a   0.774          0.271        5.16         0.845      8.71   2.08    2.72           0.197
array_for_in            1.00     15.8     17.1    2.21     6.38    n/a   0.521          0.470        5.36         1.75       7.81   2.20    0.901          0.778
array_for_of            1.00      8.38     8.89   1.06     6.85    n/a   0.508          0.364        5.43         1.13       6.06   1.81    3.00           0.358
math_min                1.00      8.26     8.33   1.76     5.79    n/a   1.10           0.110        6.27         1.17       6.26   1.17    1.31           0.0209
regexp_ascii            1.00      9.95     9.54   1.79     4.16    n/a   1.05           1.04         2.50         1.37       9.96   1.10    0.389          0.263
regexp_utf16            1.00      8.72     8.68   1.98     4.28    n/a   1.18           1.18         2.42         1.56       9.96   1.36    0.385          0.257
regexp_replace          1.00      7.03     6.98   2.33     4.10    n/a   1.27           0.976        3.49         1.93      50.7    5.41    0.641          0.501
string_length           1.00     26.1     28.3    1.42     8.59    n/a   0.732          0.229        6.27         0.775      9.33   2.11    2.11           0.162
string_build1           1.00     11.4     10.6    3.96    17.4     n/a   1.96           1.89         4.27         1.37      15.4    1.67    1.51           0.309
string_build1x          1.00     11.5     12.0    4.50    18.3     n/a   3.83           1.90         4.24         1.36      15.7    1.71    1.48           0.314
string_build2c          1.00     10.0     10.2    3.84    27.7     n/a   1.87           1.92         4.25         1.30      16.6    1.89    1.46           0.313
string_build2           1.00     11.0     10.8    4.01    17.8     n/a   3.93           1.95         8.84         1.68      17.7    5.43    1.58           0.320
string_build3           1.00     11.6     11.7    3.15    17.1     n/a   3.78           3.18         7.94         3.65      15.6    3.59    1.59           0.306
string_build4           1.00      2.94     2.90   1.07    10.4     n/a   1.00           0.450        2.23         1.74       4.30   1.40    0.432          0.0772
string_build_large1     1.00     10.0      9.75   3.44   863       n/a   1.78           2.04         8.51         1.19     159      4.30    1.29           0.836
string_build_large2     1.00      8.36     7.73   1.71   505       n/a   2.05           1.75         5.42         2.79     103      2.97    1.03           0.643
string_concat           1.00     20.5      8.19   4.50     5.23    n/a   5.85           5.41         3.34         1.43       9.11   1.63    0.504          0.587
string_array_join       1.00      6.83     6.24   2.23     3.00    n/a   3.62           3.48         3.44         1.32       7.29   2.42    0.974          0.917
string_template         1.00      5.33     5.35   9.33    11.0     n/a   2.90           4.23         5.68         2.33      20.5    3.42    3.44           2.06
int_to_string           1.00      5.58     5.66   1.97     5.21    n/a   1.87           1.49         4.46         1.69       7.51   1.60    1.01           0.278
int_toString            1.00      7.10     7.37   2.00     5.58    n/a   1.56           1.25         5.89         2.14       7.62   1.87    0.976          0.317
float_to_string         1.00      3.64     3.55   1.87     1.84    n/a   1.37           1.18         4.97         1.12       6.97   3.07    0.993          0.657
float_toString          1.00      3.20     3.16   1.55     1.86    n/a   0.987          0.844        4.87         0.842      6.03   2.43    2.70           0.902
float_toFixed           1.00      7.87     7.72   2.11     2.20    n/a   1.02           0.887        2.49         0.997      3.59   0.972   1.20           0.898
float_toPrecision       1.00      3.01     3.03   7.83     2.77    n/a   1.07           0.837        2.81         1.21       3.94   1.14    0.882          0.636
float_toExponential     1.00      2.96     2.95   8.24     2.92    n/a   1.16           0.930        2.82         1.23       3.82   1.16    0.912          0.621
string_to_int           1.00     11.1     11.5    5.10     5.67    n/a   1.60           0.143       12.1          4.99      17.0    6.03    1.48           0.359
string_to_float         1.00     10.4     13.0    4.26     6.11    n/a   2.44           0.295       12.9          7.77      14.8    5.81    2.52           1.85
bigint32_arith          1.00     24.5     24.3   15.1     23.0     n/a   0.974          0.190        9.17         4.49      16.6    2.45    2.62           0.373
bigint64_arith          1.00     10.1      9.95   5.90     9.57    n/a   0.433          0.0891       4.66         2.47       8.62   1.46    1.23           1.12
bigint256_arith         1.00      2.57     2.33   1.44     2.29    n/a   0.905          0.666        1.75         1.16       3.22   0.731   0.427          0.334
Geomean                 1.00     11.4     11.4    2.28     9.07    n/a   1.17           0.666        5.07         1.39      11.7    1.97    1.36           0.255
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS   v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       (interpreter)  (JIT)
empty_loop              ns      2.45      41.3       41.5      4.57      21.6   n/a      1.31           1.61        16.2          9.63     21.8       4.24     6.46          0.592
empty_down_loop         ns      2.53      41.0       42.5      4.59      24.6   n/a      1.51           1.44        14.1          2.39     20.8       4.26     5.12          0.569
empty_down_loop2        ns      2.47      47.2       51.0      4.64      26.1   n/a      4.47           1.39        21.4          4.94     59.3       6.20     6.63          0.563
empty_do_loop           ns      3.25      45.5       45.9      4.57      26.7   n/a      1.05           1.60        13.9          2.33     20.1       5.42     4.97          0.548
date_now                ns     37.6      125        206       60.2       80.2   n/a     38.8           37.2         78.4         39.5     152        23.3     31.9          25.4
date_parse              µs      2.04       4.95       4.18     2.74        n/a  n/a      3.45           3.39         8.83         1.72      9.99      3.31     5.72          4.64
prop_read               ns     11.8      194        206       19.0      138     n/a     10.5            3.24        70.3         12.5     124        27.6     22.2           1.12
prop_write              ns     10.2      155        156       10.4      112     n/a     14.6            2.03        48.4          9.30    104        18.1     20.2           1.05
prop_update             ns     14.6      306        289       29.8      193     n/a      7.50           1.87       136           23.2     225        28.7     41.0           1.61
prop_create             ns    280       2628       2632      574       3526     n/a    524            666         1669          400      2986       601      245            93.8
prop_clone              ns    148       4509       4112      214       1702     n/a    108            135         1421          412      2710       823       27.4          21.2
prop_delete             ns    584       5944       6108     1174       8539     n/a    782           1088         2738         1334      4353      1144      540           503
array_read              ns     27.9      404        427       55.0      260     n/a     23.9            8.16       144           26.0     296        62.8     84.8           5.05
array_write             ns     19.9      237        235       25.2      220     n/a     14.7            7.39       113           22.1     638        33.5     64.3           1.62
array_update            ns     31.4      516        608       85.2      316     n/a     16.2           12.5        176           60.5     630        63.4    142             4.27
array_prop_create       µs      6.88     128        129       23.7       48.9   n/a      9.78           7.58        28.5          8.60     95.7      12.0     16.6           2.44
array_slice             ns    697      36642      39359     2857      12922     n/a   2749           2623        21525         1289     26853     10273      123           101
array_length_read       ns     12.6      201        200       18.1      104     n/a     10.5            3.02        69.5         12.2     126        29.9     22.1           3.26
array_length_decr       µs      7.62     120        117       58.6       62.4   n/a      7.62           5.88        60.7         14.6      84.5      22.0     26.9          18.3
array_hole_length_decr  µs     17.5      142        148       71.0      107     n/a      7.28           5.89        91.5         49.2     155        48.0     27.2          17.6
array_push              µs      7.81      95.6       92.0     13.3       71.0   n/a      9.31           5.83        43.5          7.43     68.7      12.1      7.58          0.945
array_pop               µs      6.33      81.2       79.6     28.9       87.3   n/a     10.7            2.92        73.8         15.0      69.8      21.0      8.88          1.23
typed_array_read        ns     55.0      417        424       77.8      282     n/a     38.6            7.54       164           68.2     301        89.6     87.1           5.69
typed_array_write       ns     28.7      435        420       95.0      466     n/a     27.2            9.64       149           52.4     659        58.3     79.8           1.79
arguments_read          ns    156       3730       3794      221       1943     n/a    178             18.0        866          163          n/a    282      205            24.1
arguments_strict_read   ns    160       3670       3781      219       1928     n/a    170             17.5        696          130          n/a    254      204            26.7
global_read             ns     11.8      170        172       17.9       83.5   n/a      9.85           3.01        46.1          8.99    103        26.5     18.0           0.774
global_write            ns      7.90     253        267       16.2      148     n/a      6.92           6.09        50.7          6.66    140        14.7     15.4           0.817
global_write_strict     ns      7.63     316        298       15.7      127     n/a      6.99           6.11        51.1          6.78    139        14.3     15.5           0.810
local_destruct          ns     82.8      846        853      132       2113     n/a    126            105          605          137      3895       197      201             7.34
global_destruct         ns    100       1158       1282      139       2320     n/a    113             98.1        826          126      1345       172      196            12.9
global_destruct_strict  ns    101       1492       1303      109       2361     n/a    104             99.7        524          124      1304       172      195            12.9
global_func_call        ns     31.5      308        304       66.7      239     n/a     18.5            3.07       236           35.7     228        58.5     71.4           0.447
func_call               ns     23.8      252        251       64.5      233     n/a     15.2           23.1        175           26.6     184        59.1     67.9           0.465
func_closure_call       ns     21.9      248        251       72.8      280     n/a     87.0           26.3        182           30.0     202        65.3     64.4           9.45
int_arith               µs      4.90      85.6       81.9      8.14      36.7   n/a      3.81           1.45        27.1          4.15     42.7       9.65     9.48          0.362
float_arith             µs      7.13     140        141        9.51      45.4   n/a      5.00           1.49        32.0          6.20     59.8      12.3     17.7           0.738
map_set_string          µs    112        424        427       99.1      541     n/a    122            128          387          141       476       135       56.4          15.8
map_set_int             µs     79.1      279        279       74.8      419     n/a     85.6           64.0        224           68.3    4794        83.2     56.9          13.8
map_set_bigint          µs    137        470        465      157           n/a  n/a    224             92.7        321           84.4    8956        88.5    117            77.9
map_delete              µs    144        456        451      105        680     n/a    135            109          387          158          n/a    130       59.9          25.2
weak_map_set            µs     65.4   169055     234372     2217        187     n/a     62.3          105          143           57.6        n/a     46.1     40.0          19.0
weak_map_delete         µs    124       5199       4468      144        584     n/a    217            194          312           89.9        n/a    110       81.6          36.6
array_for               ns    557       7423       7297      846       4165     n/a    431            151         2873          471      4849      1160     1517           110
array_for_in            µs      1.56      24.6       26.7      3.44       9.95  n/a      0.812          0.733        8.36         2.74     12.2       3.44     1.41          1.21
array_for_of            ns    789       6613       7016      835       5401     n/a    401            287         4285          895      4782      1426     2365           283
math_min                µs     13.8      114        115       24.3       80.0   n/a     15.1            1.53        86.7         16.2      86.6      16.2     18.1           0.290
regexp_ascii            µs    103       1027        984      184        429     n/a    108            107          258          141      1027       113       40.2          27.2
regexp_utf16            µs    108        941        936      214        462     n/a    128            127          261          168      1076       147       41.5          27.7
regexp_replace          µs    129        904        898      299        528     n/a    163            126          450          248      6528       696       82.5          64.5
string_length           ns     12.9      337        366       18.3      111     n/a      9.44           2.95        80.9         10.0     120        27.2     27.2           2.10
string_build1           µs      7.27      83.0       77.1     28.8      127     n/a     14.3           13.7         31.1          9.95    112        12.1     11.0           2.24
string_build1x          µs      7.29      83.6       87.5     32.8      133     n/a     27.9           13.8         30.9          9.92    114        12.4     10.8           2.29
string_build2c          µs      7.45      74.7       76.3     28.6      207     n/a     13.9           14.3         31.7          9.70    124        14.1     10.9           2.33
string_build2           µs      7.07      77.5       76.2     28.4      126     n/a     27.8           13.8         62.5         11.9     125        38.4     11.2           2.26
string_build3           µs      7.48      87.1       87.2     23.6      128     n/a     28.3           23.8         59.4         27.3     117        26.9     11.9           2.29
string_build4           µs     30.6       90.2       88.7     32.7      317     n/a     30.7           13.8         68.3         53.2     132        42.9     13.2           2.37
string_build_large1     µs    169       1693       1644      579     145449     n/a    301            344         1434          200     26833       724      217           141
string_build_large2     µs    269       2246       2077      459     135556     n/a    550            470         1456          750     27553       798      276           173
string_concat           ns    397       8112       3247     1783       2074     n/a   2320           2146         1326          568      3613       648      200           233
string_array_join       ns    250       1710       1562      559        751     n/a    906            872          862          331      1826       607      244           230
string_template         ns    137        732        735     1282       1518     n/a    398            582          781          320      2812       469      473           283
int_to_string           ns     41.8      233        236       82.1      218     n/a     78.2           62.4        186           70.7     314        66.9     42.1          11.6
int_toString            ns     50.8      360        374      102        284     n/a     79.0           63.5        299          108       387        94.8     49.5          16.1
float_to_string         ns    136        494        482      253        249     n/a    186            161          675          152       945       417      135            89.2
float_toString          ns    176        562        556      273        327     n/a    174            148          857          148      1060       428      474           158
float_toFixed           ns    202       1592       1563      427        445     n/a    207            180          503          202       728       197      242           182
float_toPrecision       ns    197        594        597     1545        548     n/a    210            165          555          238       778       225      174           125
float_toExponential     ns    198        585        584     1629        577     n/a    230            184          558          243       756       228      180           123
string_to_int           ns     10.1      112        116       51.3       57.1   n/a     16.1            1.45       122           50.3     171        60.8     14.9           3.62
string_to_float         ns     12.3      128        159       52.3       75.1   n/a     29.9            3.62       159           95.5     181        71.4     31.0          22.7
bigint32_arith          µs      7.61     186        185      115        175     n/a      7.42           1.45        69.8         34.2     126        18.7     20.0           2.84
bigint64_arith          µs     18.7      188        186      110        179     n/a      8.08           1.66        87.0         46.2     161        27.2     23.0          20.9
bigint256_arith         µs     85.8      220        200      123        197     n/a     77.6           57.1        150           99.8     276        62.7     36.6          28.6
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
| date | 2026-12-08T00:32:33+09:00 | 2026-12-08T00:36:30+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.5.0-alpha.0.20261207152353-4f0e01c5f019 | v0.5.0-alpha.0.20261207152353-4f0e01c5f019 |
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
| load-start | 6.81 7.95 8.65 | 9.35 8.57 8.73 |
| load-end | 9.35 8.57 8.73 | 8.10 7.84 8.29 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
