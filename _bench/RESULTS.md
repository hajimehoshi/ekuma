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
Richards      1.00    7.88  10.6   1.70    9.97     64.8   1.23           0.236        4.33         1.27      6.88   2.02     6.94            1.61           0.0515
DeltaBlue     1.00    8.35   9.63  1.55    7.28     63.8   1.23           0.195        5.29         1.65      6.99   2.18     8.92            1.55           0.0188
Encrypt       1.00   13.1   12.9   1.49    5.88     90.2   0.878          0.199        3.29         1.10       n/a   1.95     6.10            1.78           0.0439
Decrypt       1.00   14.4   14.4   1.71    6.50     61.9   1.03           0.228        3.69         1.26       n/a   2.34     6.01            1.93           0.0401
RayTrace      1.00   15.2   15.2   1.65   10.8      50.7   1.12           0.500        6.70         1.56     11.5    2.38     7.40            1.30           0.0449
Earley        1.00    8.45   8.36  1.21    5.51     47.0   1.31           0.733        3.84         1.50       n/a   2.02     3.67            0.779          0.0644
Boyer         1.00    9.96  13.7   1.32    6.80     57.5   0.982          0.507        3.78         1.01       n/a   1.99     4.90            1.01           0.0668
RegExp        1.00   16.9   20.8   2.22    9.76       n/a  1.11           0.865       14.0          2.00     45.5   11.0     10.1             0.977          0.350
Splay         1.00    6.45   6.68  1.03    6.18     30.4   0.967          0.890        2.59         0.864     4.93   1.28     3.89            0.738          0.136
NavierStokes  1.00   19.9   23.3   1.38    7.15     82.0   1.06           0.251        4.73         1.31     13.4    2.53     9.74            2.79           0.160
Geomean       1.00   11.3   12.7   1.49    7.39     58.4   1.08           0.387        4.64         1.32     10.9    2.42     6.40            1.33           0.0692
```

<!-- END jsbench V8.relative -->

Median time of one run, in the unit of its row:

<!-- BEGIN jsbench V8.time -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                    QuickJS                   v8go           v8go
Benchmark     Unit  Ekuma   goja     Sobek   moejs   Paserati  otto      (interpreter)  (JIT)       quickjs       BeastJS  QJS      (C)      go-spidermonkey  (interpreter)  (JIT)
Richards      ms      1.16     9.14    12.2    1.97    11.6       75.1     1.42           0.273        5.01         1.47      7.98     2.34     8.04            1.86           0.0597
DeltaBlue     ms      1.93    16.1     18.6    2.99    14.1      123       2.37           0.375       10.2          3.18     13.5      4.21    17.2             2.99           0.0362
Encrypt       ms      1.96    25.7     25.3    2.93    11.6      177       1.72           0.392        6.47         2.17       n/a     3.83    12.0             3.49           0.0862
Decrypt       ms     32.0    460      460     54.8    208       1978      32.9            7.28       118           40.2        n/a    74.8    192              61.6            1.28
RayTrace      ms      8.45   129      129     13.9     91.4      429       9.45           4.23        56.7         13.2      97.2     20.1     62.6            11.0            0.380
Earley        ms      1.99    16.8     16.6    2.40    11.0       93.5     2.61           1.46         7.63         2.99       n/a     4.02     7.29            1.55           0.128
Boyer         ms     30.3    302      415     39.9    206       1744      29.8           15.4        115           30.7        n/a    60.2    149              30.6            2.02
RegExp        ms     12.8    216      265     28.4    125           n/a   14.2           11.0        179           25.6     581      140      129              12.5            4.46
Splay         µs    808     5208     5401    832     4993      24556     782            719         2097          698      3981     1033     3144             596            110
NavierStokes  ms     19.1    380      445     26.3    136       1566      20.2            4.78        90.2         24.9     256       48.2    186              53.2            3.06
```

<!-- END jsbench V8.time -->

## QuickJS microbench

Time relative to Ekuma's:

<!-- BEGIN jsbench Micro.relative -->

```
                                                                         go-quickjs     go-quickjs  modernc.org/                   QuickJS                   v8go           v8go
Benchmark               Ekuma  goja     Sobek    moejs   Paserati  otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS     (C)      go-spidermonkey  (interpreter)  (JIT)
empty_loop              1.00     17.2     17.2    1.91     8.89    n/a   0.529          0.592        5.94         1.00       8.91   1.76    11.1             2.45           0.235
empty_down_loop         1.00     16.3     17.3    1.81     9.71    n/a   0.416          0.547        5.51         0.928      8.21   1.65     9.96            1.94           0.213
empty_down_loop2        1.00     18.5     18.3    1.71     9.64    n/a   1.75           0.544        6.27         1.42      12.9    2.12     9.88            2.39           0.219
empty_do_loop           1.00     18.5     18.3    1.94    11.0     n/a   0.472          0.643        5.59         0.977      8.33   2.21     6.84            2.02           0.224
date_now                1.00      3.11     3.10   0.915    2.09    n/a   0.951          0.906        2.14         1.05       3.78   0.582    4.25            0.762          0.621
date_parse              1.00      2.65     2.51   1.78      n/a    n/a   2.10           2.09         5.62         1.10       6.06   2.20     2.65            3.04           2.73
prop_read               1.00     16.2     16.5    1.54    10.9     n/a   0.860          0.258        5.41         1.01      10.3    2.37    19.3             2.22           0.0981
prop_write              1.00     17.9     18.3    1.20    12.4     n/a   0.762          0.241        6.08         1.10      12.6    2.11    13.1             2.08           0.0685
prop_update             1.00     19.5     20.2    2.13    15.0     n/a   0.526          0.122        6.22         1.34      15.7    1.94    13.2             2.82           0.116
prop_create             1.00      9.79     9.79   2.00    11.1     n/a   1.77           1.26         4.23         1.42      10.6    2.19     3.39            0.924          0.348
prop_clone              1.00     26.6     26.6    1.39    11.7     n/a   0.791          0.805        9.76         2.68      16.2    6.21    35.8             0.190          0.150
prop_delete             1.00     10.3     10.3    2.09    15.2     n/a   1.20           1.78         4.21         1.61       7.08   2.08    14.2             0.958          0.750
array_read              1.00     14.4     14.4    2.05     8.44    n/a   0.805          0.259        5.02         0.910     10.4    2.22    11.3             2.60           0.167
array_write             1.00     11.6     11.7    1.24    11.0     n/a   0.712          0.371        5.66         1.11      31.4    1.62    13.4             3.22           0.0690
array_update            1.00     16.2     18.3    2.63    10.3     n/a   0.511          0.392        5.43         2.04      19.3    2.04    19.0             4.14           0.114
array_prop_create       1.00     16.0     18.2    3.56     7.58    n/a   1.18           0.902        3.88         1.36      13.5    1.82     7.63            2.27           0.333
array_slice             1.00    126       74.8    4.88    16.5     n/a   3.45           3.50        29.4          1.67      36.3   14.1      1.21            0.156          0.120
array_length_read       1.00     15.8     15.2    1.44     8.69    n/a   0.772          0.242        5.72         0.971      9.69   2.20    12.8             2.52           0.184
array_length_decr       1.00     18.5     16.8    8.06     8.12    n/a   0.997          0.802        8.05         1.98      17.4    3.96    12.6             4.14           2.74
array_hole_length_decr  1.00      8.12     8.55   3.81     6.36    n/a   0.490          0.400        5.86         2.93       9.26   3.34     4.46            1.60           1.07
array_push              1.00     11.3     11.6    1.70     9.60    n/a   0.836          0.379        4.79         0.882      8.07   1.44     7.06            0.954          0.119
array_pop               1.00     11.7     11.8    4.42    12.5     n/a   1.49           0.446       10.8          2.34      10.4    3.07     9.67            1.29           0.188
typed_array_read        1.00      7.35     7.40   1.40     4.94    n/a   0.705          0.134        2.81         1.09       5.13   1.15     6.47            1.49           0.0829
typed_array_write       1.00     18.3     16.6    3.71    18.6     n/a   1.07           0.371        5.89         2.21      26.6    2.31    14.8             3.05           0.0571
arguments_read          1.00     24.1     24.8    1.33    12.1     n/a   1.09           0.113        5.62         0.837       n/a   1.79     6.95            1.30           0.214
arguments_strict_read   1.00     23.5     23.5    1.37    12.5     n/a   1.10           0.113        3.76         0.836       n/a   1.52     6.95            1.34           0.217
global_read             1.00     16.6     17.4    1.64     7.44    n/a   0.904          0.276        4.22         0.820      9.40   2.44    10.8             1.50           0.0639
global_write            1.00     36.1     34.4    2.39    18.4     n/a   1.02           0.862        7.11         0.965     19.9    2.10    18.5             2.17           0.116
global_write_strict     1.00     43.6     43.1    2.29    18.5     n/a   0.995          0.883        7.25         0.966     20.5    2.10    19.7             2.22           0.119
local_destruct          1.00     14.1     10.9    1.45    24.8     n/a   1.32           1.00         6.78         1.60      45.4    2.20    44.6             2.23           0.0853
global_destruct         1.00     11.1     11.0    1.02    20.1     n/a   0.961          0.923        4.86         1.13      12.3    1.59    36.9             1.81           0.121
global_destruct_strict  1.00      6.45     6.48   0.534   11.9     n/a   0.537          0.469        2.59         0.598      6.49   0.859   19.2             0.928          0.0688
global_func_call        1.00      9.46    10.4    2.41     7.89    n/a   0.561          0.0930       5.37         0.896      6.82   1.77     8.19            2.35           0.0160
func_call               1.00     11.0     10.3    2.80     9.98    n/a   0.671          0.984        7.65         1.13       7.96   2.55     9.27            3.17           0.0192
func_closure_call       1.00     11.1      9.32   2.67     9.96    n/a   3.13           0.908        6.12         1.12       6.83   2.18    11.1             3.19           0.225
int_arith               1.00     18.6     18.5    1.72     7.62    n/a   0.810          0.323        6.19         0.934      9.97   2.22     9.78            2.39           0.0777
float_arith             1.00     19.0     19.4    1.33     6.29    n/a   0.618          0.211        4.51         0.894      8.64   1.84     8.77            2.58           0.107
map_set_string          1.00      3.51     3.27   0.685    3.69    n/a   0.836          0.671        2.74         0.980      3.45   0.940    5.93            0.509          0.192
map_set_int             1.00      3.86     3.91   1.03     5.65    n/a   1.09           0.865        3.13         0.940     63.5    1.08     4.37            0.758          0.222
map_set_bigint          1.00      4.12     4.05   1.43      n/a    n/a   1.05           0.688        2.98         0.819     85.3    0.828    4.53            1.09           0.718
map_delete              1.00      4.66     3.85   0.796    4.84    n/a   0.958          0.778        4.07         1.19        n/a   0.921    3.69            0.418          0.176
weak_map_set            1.00   3796     2062     32.8      3.07    n/a   0.966          1.54         2.17         0.877       n/a   0.706    3.21            0.606          0.275
weak_map_delete         1.00     38.5     46.9    1.32     8.15    n/a   1.77           1.63         2.59         0.759       n/a   0.943    3.87            0.667          0.279
array_for               1.00     13.0     13.0    1.83     8.36    n/a   0.820          0.281        5.34         0.853      8.53   2.24    10.4             2.66           0.190
array_for_in            1.00     17.0     21.4    2.44     6.73    n/a   0.522          0.480        5.54         1.78      15.2    3.07     4.73            1.23           0.762
array_for_of            1.00      7.95     7.95   1.11     7.00    n/a   0.490          0.368        5.38         1.06       6.24   1.76    69.3             2.95           0.355
math_min                1.00      8.85     8.36   1.98     6.00    n/a   1.00           0.104        4.93         1.22       6.11   1.13     8.59            1.27           0.0211
regexp_ascii            1.00      8.87     8.93   1.58     4.43    n/a   1.02           1.09         4.04         1.38      11.9    1.10     3.89            0.454          0.250
regexp_utf16            1.00      8.68     8.67   2.18     3.90    n/a   1.39           1.31         2.58         1.62      10.9    1.29     3.82            0.399          0.252
regexp_replace          1.00      7.26     7.20   2.27     3.90    n/a   1.25           0.978        3.58         1.98      42.3    4.83    15.0             0.631          0.499
string_length           1.00     20.5     21.2    1.11     6.28    n/a   0.482          0.171        4.62         0.568      6.24   1.51     6.48            1.54           0.166
string_build1           1.00     11.4     12.1    4.69    20.5     n/a   2.05           1.96         4.85         1.53      16.3    1.77     7.86            1.74           0.351
string_build1x          1.00     11.5     11.5    4.32    19.3     n/a   4.18           2.06         5.03         1.45      18.0    1.91     7.53            1.68           0.341
string_build2c          1.00      9.67     9.65   3.65    28.0     n/a   1.73           1.86         4.31         1.25      16.2    1.80     8.03            1.34           0.286
string_build2           1.00     10.7     10.0    3.77    16.5     n/a   3.63           1.75         8.39         1.50      19.5    5.29     6.97            1.51           0.317
string_build3           1.00     12.5     13.4    3.72    18.2     n/a   7.38           4.39         8.87         3.97      16.5    3.83     7.09            1.65           0.350
string_build4           1.00      2.72     2.68   1.03     4.39    n/a   1.19           0.599        3.30         1.56       6.36   1.59     2.13            0.385          0.0927
string_build_large1     1.00      9.41     9.50   3.42   852       n/a   1.73           2.08         8.64         1.19     162      4.33     6.41            1.35           0.906
string_build_large2     1.00     10.6     10.8    2.62   764       n/a   3.15           2.69         8.21         4.16     156      4.06     5.81            1.44           0.842
string_concat           1.00      7.23     7.13   7.24     7.79    n/a   7.16           7.35         4.39         2.46      20.1    3.45    21.4             1.05           0.740
string_array_join       1.00      6.21     5.39   1.81     2.48    n/a   3.22           3.15         2.86         1.07       6.06   2.05     1.75            0.816          0.770
string_template         1.00      5.95     6.15  11.5     12.9     n/a   3.31           4.99         6.94         2.79      24.5    3.07     8.53            2.14           1.09
int_to_string           1.00      5.97     6.14   2.58     5.75    n/a   2.08           1.61         4.53         1.81       7.47   1.70     3.18            1.02           0.280
int_toString            1.00      7.36     7.26   2.04     5.52    n/a   1.63           1.27         5.61         1.51       7.63   1.72     6.99            0.930          0.322
float_to_string         1.00      3.52     3.43   1.83     1.78    n/a   1.34           1.19         4.90         1.09       6.54   2.98     2.98            0.941          0.624
float_toString          1.00      3.50     9.60   2.46     2.01    n/a   0.979          0.873        4.88         0.879      6.11   2.70     4.36            0.827          0.567
float_toFixed           1.00      7.89     7.80   2.17     2.24    n/a   1.10           0.903        2.67         1.13       3.53   0.984    3.32            1.22           0.922
float_toPrecision       1.00      3.10     2.97   7.95     2.79    n/a   1.06           0.865        3.62         1.67       3.98   1.18     3.76            1.01           0.643
float_toExponential     1.00      3.04     3.08   8.46     2.97    n/a   1.13           0.897        2.74         1.16       3.77   1.14     3.50            0.917          0.621
string_to_int           1.00     12.1     13.1    5.48     6.10    n/a   1.59           0.150       12.3          4.88      17.9    7.25     6.05            1.48           0.365
string_to_float         1.00     10.6     14.2    4.34     6.06    n/a   3.00           0.315       13.4          8.16      16.4    6.80     7.06            2.67           1.84
bigint32_arith          1.00     25.6     24.6   14.8     24.8     n/a   0.910          0.188        8.59         4.54      16.5    2.42    14.8             2.99           2.70
bigint64_arith          1.00      9.81     9.88   5.83     9.30    n/a   0.373          0.0851       4.55         2.38       9.10   1.34     5.73            1.26           1.16
bigint256_arith         1.00      3.71     3.68   2.29     3.95    n/a   1.96           1.22         3.07         1.90       5.05   1.09     3.32            0.679          0.418
Geomean                 1.00     11.6     11.6    2.35     9.15    n/a   1.15           0.660        5.10         1.37      12.1    2.01     7.73            1.37           0.258
```

<!-- END jsbench Micro.relative -->

Median time of one iteration of the loop of a function, in the unit of its row:

<!-- BEGIN jsbench Micro.time -->

```
                                                                                      go-quickjs     go-quickjs  modernc.org/                     QuickJS                    v8go           v8go
Benchmark               Unit  Ekuma   goja       Sobek      moejs    Paserati   otto  (interpreter)  (JIT)       quickjs       BeastJS  QJS       (C)       go-spidermonkey  (interpreter)  (JIT)
empty_loop              ns      2.29      39.5       39.4      4.37      20.4   n/a      1.21           1.36        13.6          2.29     20.4       4.04     25.5             5.62          0.539
empty_down_loop         ns      2.48      40.6       43.0      4.48      24.1   n/a      1.03           1.36        13.7          2.31     20.4       4.11     24.7             4.81          0.530
empty_down_loop2        ns      2.51      46.5       45.9      4.28      24.2   n/a      4.38           1.36        15.8          3.57     32.5       5.33     24.8             6.00          0.549
empty_do_loop           ns      2.37      44.0       43.5      4.61      26.1   n/a      1.12           1.53        13.3          2.32     19.8       5.25     16.2             4.80          0.532
date_now                ns     38.0      118        118       34.7       79.3   n/a     36.1           34.4         81.2         39.7     143        22.1     161              28.9          23.6
date_parse              µs      1.36       3.59       3.41     2.42        n/a  n/a      2.85           2.84         7.62         1.49      8.22      2.99      3.60            4.12          3.70
prop_read               ns     11.6      188        191       17.8      126     n/a      9.96           2.98        62.7         11.7     119        27.5     224              25.7           1.14
prop_write              ns      7.98     143        146        9.62      98.6   n/a      6.08           1.93        48.5          8.80    100        16.8     105              16.6           0.546
prop_update             ns     14.1      276        286       30.1      212     n/a      7.44           1.72        88.0         18.9     222        27.5     187              39.9           1.64
prop_create             ns    282       2760       2760      565       3132     n/a    500            355         1194          401      2986       617       956             261            98.1
prop_clone              ns    139       3689       3690      192       1617     n/a    110            112         1354          372      2246       862      4959              26.3          20.8
prop_delete             ns    527       5454       5448     1104       8011     n/a    632            938         2219          848      3735      1099      7466             505           396
array_read              ns     27.3      392        394       55.8      230     n/a     22.0            7.07       137           24.8     284        60.6     307              71.0           4.54
array_write             ns     19.3      223        226       23.9      212     n/a     13.8            7.17       109           21.3     605        31.3     258              62.2           1.33
array_update            ns     30.2      489        552       79.4      312     n/a     15.4           11.9        164           61.8     583        61.7     574             125             3.45
array_prop_create       µs      6.73     107        122       24.0       51.0   n/a      7.92           6.07        26.1          9.14     90.7      12.3      51.3            15.3           2.24
array_slice             ns    735      92578      55026     3588      12160     n/a   2540           2573        21607         1231     26721     10398       890             114            87.9
array_length_read       ns     12.3      194        186       17.7      107     n/a      9.47           2.97        70.1         11.9     119        27.0     156              30.9           2.25
array_length_decr       µs      7.51     139        126       60.6       61.0   n/a      7.49           6.02        60.5         14.8     130        29.8      94.3            31.1          20.5
array_hole_length_decr  µs     16.0      130        137       60.9      102     n/a      7.82           6.40        93.6         46.8     148        53.3      71.2            25.5          17.1
array_push              µs      7.71      87.3       89.5     13.1       74.1   n/a      6.45           2.92        36.9          6.80     62.3      11.1      54.5             7.36          0.917
array_pop               µs      6.32      74.1       74.4     27.9       79.2   n/a      9.40           2.81        67.9         14.8      66.0      19.4      61.1             8.18          1.19
typed_array_read        ns     54.8      403        405       76.5      271     n/a     38.6            7.35       154           59.9     281        63.2     354              81.7           4.54
typed_array_write       ns     24.0      438        397       88.9      447     n/a     25.6            8.89       141           52.9     636        55.4     356              73.0           1.37
arguments_read          ns    151       3646       3753      201       1838     n/a    164             17.1        850          127          n/a    271      1051             197            32.4
arguments_strict_read   ns    150       3522       3527      205       1870     n/a    165             16.9        564          125          n/a    227      1042             201            32.6
global_read             ns     10.7      177        186       17.5       79.4   n/a      9.64           2.94        45.0          8.75    100        26.0     115              16.0           0.682
global_write            ns      6.89     249        237       16.4      127     n/a      7.03           5.94        49.0          6.65    137        14.4     128              14.9           0.797
global_write_strict     ns      6.73     293        290       15.4      125     n/a      6.70           5.95        48.8          6.50    138        14.2     133              15.0           0.799
local_destruct          ns     83.9     1179        918      122       2080     n/a    110             84.2        568          134      3804       185      3744             187             7.15
global_destruct         ns    105       1162       1152      107       2098     n/a    100             96.6        509          118      1287       166      3862             189            12.7
global_destruct_strict  ns    204       1313       1319      109       2421     n/a    109             95.5        528          122      1322       175      3901             189            14.0
global_func_call        ns     32.9      312        343       79.3      260     n/a     18.5            3.06       177           29.5     225        58.4     270              77.5           0.526
func_call               ns     23.3      255        240       65.3      232     n/a     15.6           22.9        178           26.2     185        59.5     216              73.9           0.447
func_closure_call       ns     28.0      310        261       74.6      279     n/a     87.7           25.4        171           31.3     191        61.0     310              89.3           6.31
int_arith               µs      4.59      85.4       84.9      7.90      35.0   n/a      3.72           1.48        28.4          4.29     45.8      10.2      44.9            11.0           0.357
float_arith             µs      6.93     131        134        9.20      43.6   n/a      4.28           1.46        31.2          6.19     59.9      12.7      60.7            17.9           0.743
map_set_string          µs    139        487        454       95.2      512     n/a    116             93.1        380          136       479       130       823              70.7          26.7
map_set_int             µs     71.0      274        277       72.8      401     n/a     77.6           61.4        222           66.7    4504        76.3     310              53.8          15.8
map_set_bigint          µs    101        416        409      144           n/a  n/a    106             69.4        301           82.6    8605        83.5     457             110            72.4
map_delete              µs    139        645        534      110        670     n/a    133            108          564          165          n/a    128       511              57.9          24.3
weak_map_set            µs     64.0   243048     132028     2097        197     n/a     61.8           98.5        139           56.2        n/a     45.2     205              38.8          17.6
weak_map_delete         µs    121       4650       5653      160        984     n/a    214            197          313           91.6        n/a    114       467              80.4          33.7
array_for               ns    549       7151       7117     1006       4590     n/a    450            154         2932          469      4683      1228      5719            1461           105
array_for_in            µs      1.58      26.8       33.7      3.85      10.6   n/a      0.823          0.756        8.73         2.81     24.0       4.84      7.45            1.94          1.20
array_for_of            ns    815       6480       6475      903       5701     n/a    399            300         4387          866      5086      1430     56437            2403           289
math_min                µs     13.9      123        116       27.5       83.2   n/a     13.9            1.44        68.2         16.9      84.7      15.7     119              17.6           0.292
regexp_ascii            µs    109        970        977      173        484     n/a    111            119          442          151      1298       121       425              49.6          27.3
regexp_utf16            µs    105        908        907      228        408     n/a    145            137          270          170      1135       134       399              41.7          26.4
regexp_replace          µs    122        887        880      277        477     n/a    152            119          437          242      5174       590      1831              77.1          61.0
string_length           ns     17.3      355        367       19.2      109     n/a      8.34           2.95        79.9          9.82    108        26.1     112              26.6           2.87
string_build1           µs      6.73      76.7       81.2     31.5      138     n/a     13.8           13.2         32.6         10.3     110        11.9      52.9            11.7           2.36
string_build1x          µs      6.47      74.1       74.3     28.0      125     n/a     27.1           13.4         32.6          9.41    117        12.3      48.7            10.9           2.21
string_build2c          µs      7.82      75.6       75.5     28.6      219     n/a     13.5           14.6         33.7          9.76    126        14.1      62.9            10.5           2.24
string_build2           µs      7.55      81.1       75.6     28.5      124     n/a     27.4           13.2         63.3         11.3     147        39.9      52.7            11.4           2.39
string_build3           µs      7.03      87.6       94.0     26.2      128     n/a     51.9           30.9         62.4         27.9     116        26.9      49.8            11.6           2.46
string_build4           µs     30.1       81.9       80.5     31.0      132     n/a     35.8           18.0         99.2         47.0     191        47.9      64.0            11.6           2.79
string_build_large1     µs    161       1517       1533      552     137387     n/a    278            335         1394          192     26090       698      1034             217           146
string_build_large2     µs    172       1823       1858      452     131463     n/a    543            464         1413          717     26901       700      1000             247           145
string_concat           ns    227       1639       1617     1641       1766     n/a   1624           1667          995          558      4555       783      4846             239           168
string_array_join       ns    290       1802       1564      524        719     n/a    933            913          831          312      1758       594       508             237           223
string_template         ns    115        684        708     1325       1484     n/a    381            574          798          320      2819       352       981             246           126
int_to_string           ns     36.8      219        226       94.8      212     n/a     76.3           59.4        166           66.7     275        62.6     117              37.4          10.3
int_toString            ns     48.6      357        353       99.1      268     n/a     79.3           61.6        272           73.4     371        83.7     340              45.1          15.6
float_to_string         ns    134        472        459      245        238     n/a    180            159          656          145       876       399       398             126            83.5
float_toString          ns    166        582       1598      409        335     n/a    163            145          813          146      1016       450       725             138            94.3
float_toFixed           ns    196       1545       1528      425        439     n/a    215            177          523          220       692       193       650             239           181
float_toPrecision       ns    191        591        567     1516        532     n/a    202            165          691          318       759       226       718             193           123
float_toExponential     ns    198        601        610     1672        588     n/a    224            177          542          229       745       225       692             181           123
string_to_int           ns      9.86     119        129       54.0       60.2   n/a     15.7            1.47       121           48.1     177        71.5      59.7            14.6           3.60
string_to_float         ns     11.6      123        165       50.5       70.4   n/a     34.8            3.66       155           94.8     191        79.0      82.0            31.1          21.4
bigint32_arith          µs      7.68     197        189      113        191     n/a      6.99           1.44        66.0         34.8     126        18.6     114              22.9          20.7
bigint64_arith          µs     18.6      183        184      109        173     n/a      6.96           1.59        84.9         44.3     170        25.0     107              23.6          21.6
bigint256_arith         µs     52.8      196        195      121        209     n/a    104             64.5        162          101       267        57.6     176              35.9          22.1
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
| date | 2026-12-10T03:50:50+09:00 | 2026-12-10T03:55:02+09:00 |
| os | macOS 27.2 | macOS 27.2 |
| go | go1.27.4 | go1.27.4 |
| github.com/hajimehoshi/ekuma | v0.6.0-alpha.0.20261209183608-485d2ae99f22 | v0.6.0-alpha.0.20261209183608-485d2ae99f22 |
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
| github.com/goccy/go-spidermonkey | v0.5.0 | v0.5.0 |
| github.com/tommie/v8go | v0.45.0 | v0.45.0 |
| rounds | 1 | 1 |
| benchtime | 1s | 200ms |
| load-start | 5.22 4.77 5.39 | 5.44 4.89 5.27 |
| load-end | 5.44 4.89 5.27 | 4.22 4.28 4.78 |
| goos | darwin | darwin |
| goarch | arm64 | arm64 |
| pkg | github.com/hajimehoshi/ekuma/_bench | github.com/hajimehoshi/ekuma/_bench |
| cpu | Apple M3 Pro | Apple M3 Pro |

<!-- END jsbench environment -->
